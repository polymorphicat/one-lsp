#!/usr/bin/env python3
"""Require exact destinations before, during and after two independent edits."""
import argparse
import gzip
from hashlib import sha256
import json
from pathlib import Path
import sys

from probes import HERE, PROJECTS, point, save, session
from large import changed, opened
from run import describe, validate
from verification import assess, edit_targets, mutation, safe


def anchor(root, key, queries):
    """Keep a sibling source open without preopening any graded site."""
    used = {q["path"] for q in queries} | {q["definition"]["path"] for q in queries}
    caller = root / PROJECTS[key]["caller"]
    for directory in [caller.parent, caller.parent.parent]:
        if not directory.is_relative_to(root):
            continue
        for path in sorted(directory.glob("*" + caller.suffix)):
            name = path.relative_to(root).as_posix()
            if name not in used and path.is_file() and not path.is_symlink():
                return name
    raise ValueError(f"{key}: no independent anchor")


def exercise(client, query, number, timeout):
    root = client.root
    source = root / query["path"]
    before = source.read_text(encoding="utf-8")
    call = point(root, query)
    target = point(root, query["definition"])
    original = (root / query["definition"]["path"]).read_text(encoding="utf-8")
    mutant = mutation(before, query, number)
    def lookup():
        return client.request("definition", call, timeout)

    client.open(call)
    row = {"initial": lookup()}
    changed(client, call, 2, mutant)
    row["absent"] = lookup()
    changed(client, call, 3, before)
    row["restored"] = lookup()
    # An empty unsaved version masks the old disk contents. This exercises
    # invalidation without modifying a single file in the locked source tree.
    opened(client, target, client.lang, original)
    client.documents.add(target["textDocument"]["uri"])
    changed(client, target, 2, "")
    row["removed"] = lookup()
    client.release(target)
    row["reopened"] = lookup()
    client.release(call)
    return row


def run(args, key):
    raw = (args.plans / (key + ".json")).read_bytes()
    plan = json.loads(raw)
    edited = edit_targets(plan, sha256(raw).hexdigest())
    root = (args.sources / key).resolve()
    detail = {"planSha256": sha256(raw).hexdigest(), "sourceSha256": validate(root, key, plan),
              "server": describe(key, args.one_lsp), "replies": []}
    with session(root, key, args.out / "logs", args.one_lsp) as client:
        detail["anchor"] = None
        if args.retain:
            detail["anchor"] = anchor(root, key, plan["queries"])
            client.open(point(root, {"path": detail["anchor"], "line": 0, "character": 0}))
        for i, query in enumerate(plan["queries"]):
            row = exercise(client, query, i, args.timeout)
            detail["replies"].append(row)
            if (i+1) % 10 == 0:
                print(key, i+1, "paired cases", flush=True)
    summary = assess(plan["queries"], detail["replies"], edited)
    path = args.out / "raw" / (key + ".json.gz")
    path.parent.mkdir(exist_ok=True, parents=True)
    path.write_bytes(gzip.compress(json.dumps(detail, separators=(",", ":")).encode(), mtime=0))
    save(args.out / "summary" / (key + ".json"), summary)
    print(key, {k:v for k,v in summary.items() if k != "failed"}, flush=True)
    return summary


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--sources", type=Path, required=True)
    cli.add_argument("--plans", type=Path, default=HERE / "plans")
    cli.add_argument("--one-lsp", type=Path, required=True)
    cli.add_argument("--out", type=Path, required=True)
    cli.add_argument("--timeout", type=int, default=90)
    cli.add_argument("--projects", nargs="+", choices=PROJECTS, default=list(PROJECTS))
    cli.add_argument("--retain", action="store_true", help="keep a separate ungraded source open")
    flags = cli.add_mutually_exclusive_group()
    flags.add_argument("--require-all", action="store_true", help="also fail on unresolved positives")
    flags.add_argument("--collect", action="store_true", help="record failures for diagnosis")
    args = cli.parse_args()
    results = [run(args, key) for key in args.projects]
    return int(not args.collect and any(not safe(row) or (args.require_all and row["unresolved"]) for row in results))


if __name__ == "__main__":
    sys.exit(main())
