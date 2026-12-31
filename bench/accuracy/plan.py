"""Pick seeded cross-file call sites with a native server, before querying One LSP."""
from collections import Counter
from hashlib import sha256
from heapq import nsmallest
from pathlib import Path
import argparse
import json
import re
import signal
import subprocess

from probes import PROJECTS, point, save, session

SEED = 20261231
CALL = re.compile(r"\b([a-zA-Z_]\w*)[ \t]*(?=\()", re.ASCII)
KEYWORDS = set("if for while return switch match catch with try import type func fn def class function except throw new super self assert print".split())
DECL = re.compile(r"\b(?:func|fn|def|class|function)\s+$")


def go_suffixes():
    platforms = subprocess.check_output(["go", "tool", "dist", "list"], timeout=15, text=True)
    return {part for pair in platforms.splitlines() for part in pair.split("/")}


def generated_or_constrained(file, text, suffixes):
    # Avoid changing a gopls session's target OS when a Windows-only file is opened.
    head = text[:4096]
    suffix = file.stem.removesuffix("_test").split("_")[1:]
    return (("DO NOT EDIT" in head and "Code generated" in head)
            or bool(re.search(r"^//(?:go:build| ?\+build) ", head, re.MULTILINE))
            or bool(suffix and suffix[-1] in suffixes))


def candidates(root, key, seed):
    if key == "gvy":
        from groovy_control import sites
        yield from sites(root, seed)
        return
    suffixes = go_suffixes() if key == "go" else set()
    for scope in PROJECTS[key]["scopes"]:
        for file in (root / scope).rglob("*" + PROJECTS[key]["extension"]):
            if file.is_symlink() or file.name.endswith(".d.ts"):
                continue
            path = file.relative_to(root).as_posix()
            text = file.read_text(encoding="utf-8")
            if key == "go" and generated_or_constrained(file, text, suffixes):
                continue
            for line, code in enumerate(text.split("\n")):
                if code.lstrip().startswith(("#", "//", "/*", "*")):
                    continue
                for match in CALL.finditer(code):
                    symbol = match[1]
                    prefix = code[:match.start()]
                    if symbol in KEYWORDS or DECL.search(prefix):
                        continue
                    character = len(prefix.encode("utf-16-le")) // 2
                    order = f"{seed}/{key}/{path}/{line}/{character}".encode()
                    yield sha256(order).digest(), path, line, character, symbol


def rejected(reply, path, seen):
    if "error" in reply:
        return reply["error"]
    if reply.get("malformed"):
        return "malformed"
    if reply.get("external"):
        return "external"
    locations = reply["locations"]
    if not locations:
        return "unresolved"
    if len(locations) != 1:
        return "ambiguous"
    if locations[0][0] == path:
        return "sameFile"
    if locations[0] in seen:
        return "duplicate"
    return None


def audit(root, key, plan):
    """Verify selected calls really occur in the claimed seeded prefix, in order."""
    selected = [(q["path"], q["line"], q["character"], q["symbol"]) for q in plan["queries"]]
    tested = len(selected) + sum(plan["rejected"].values())
    if tested > plan["limit"] or len(selected) != plan["requested"]:
        raise ValueError("sample size exceeds the recorded budget or is incomplete")
    ranked = nsmallest(tested, candidates(root, key, plan["seed"]))
    ranks = {sample[1:]: rank for rank, sample in enumerate(ranked, 1)}
    found = [ranks.get(item, 0) for item in selected]
    if not found or min(found) < 1 or found != sorted(set(found)) or found[-1] != tested:
        raise ValueError("query order or recorded rejection count does not match the seeded prefix")
    return tested


def build(args):
    key = args.project
    root = (args.sources / key).resolve()
    order = nsmallest(args.limit, candidates(root, key, args.seed))
    print(f"{key}: ranked {len(order)} candidate positions", flush=True)
    seen = set()
    counts = Counter()
    case = PROJECTS[key]
    queries = []
    result = {"repo": case["repo"], "revision": case["revision"], "language": case["language"],
              "seed": args.seed, "requested": args.count, "limit": args.limit, "rejected": counts,
              "queries": queries}
    with session(root, key, args.out / "logs") as client:
        for _, path, line, character, symbol in order:
            query = {"path": path, "line": line, "character": character, "symbol": symbol}
            target = point(root, query)
            # LuaLS already indexed the closed files during the startup probe.
            # Reopening each candidate invalidates its workspace diagnostics.
            if key != "lua":
                client.open(target)
            reply = client.request("definition", target, args.timeout)
            if key != "lua":
                client.release(target)
            reason = rejected(reply, path, seen)
            if reason:
                counts[reason] += 1
                continue
            loc = reply["locations"][0]
            seen.add(loc)
            query["definition"] = dict(zip(("path", "line", "character"), loc))
            queries.append(query)
            if len(queries) == 1 or len(queries) % 10 == 0 or len(queries) == args.count:
                print(f"{key}: {len(queries)} selected, {sum(counts.values())} excluded", flush=True)
                save(args.out / "plans" / f"{key}.json", result)
            if len(queries) == args.count:
                return
    raise RuntimeError(f"only {len(queries)} eligible targets in the first {len(order)} candidates")


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("project", choices=PROJECTS)
    parser.add_argument("--sources", type=Path, required=True)
    action = parser.add_mutually_exclusive_group(required=True)
    action.add_argument("--out", type=Path, help="generate a fresh native sample")
    action.add_argument("--audit", type=Path, help="verify the seeded ordering of an existing plan")
    parser.add_argument("--seed", type=int, default=SEED)
    parser.add_argument("--count", type=int, default=100)
    parser.add_argument("--limit", type=int, default=5000)
    parser.add_argument("--timeout", type=float, default=60)
    args = parser.parse_args()
    if args.audit:
        plan = json.loads(args.audit.read_text(encoding="utf-8"))
        total = audit((args.sources / args.project).resolve(), args.project, plan)
        print(f"{args.project}: verified caller order in the first {total} candidates")
    else:
        build(args)
