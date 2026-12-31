#!/usr/bin/env python3
"""Replay fixed C++17 call sites, keeping unsupported positives visible."""
import argparse
from contextlib import closing
import hashlib
from itertools import groupby
import json
from pathlib import Path
import subprocess
import sys

from probes import HERE, Client, Probe, initialize, point, save
from strict import exercise
from verification import assess, exact, safe

PLAN = HERE / "extras" / "abseil.json"


class CppProbe(Probe):
    lang = "cpp"
    native_key = None

    def ask(self, name, params, limit=25):
        if name == "initialize":
            params["initializationOptions"]["fallbackFlags"] = ["-I" + str(self.root), "-std=c++17"]
        # Use initialize's actual index mode. The main suite's Probe pins
        # onDemand and would otherwise silently change a preload test.
        return Client.ask(self, name, params, limit)


def checksum(file):
    with file.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def verify(root, plan):
    for name, sha in plan["sha"].items():
        if checksum(root / name) != sha:
            raise ValueError(f"unexpected source at {name}")
    for query in plan["queries"]:
        x = query["definition"]
        if x["path"] == query["path"] or not {x["path"], query["path"]} <= plan["sha"].keys():
            raise ValueError("expected a pinned cross-file query")


def replay(root, command, mode, queries):
    side = "native" if mode == "native" else "one"
    rows = []
    with closing(CppProbe(command, root, sys.stderr, monitor=False)) as client:
        client.documents = set()
        info = initialize(client, "cpp", side, mode, disable_cache=True)
        if not info or info["capabilities"].get("positionEncoding", "utf-16") != "utf-16":
            raise RuntimeError("expected UTF-16 positions")
        for i, query in enumerate(queries):
            if mode == "native":
                at = point(root, query)
                client.open(at)
                rows.append(client.request("definition", at, 30))
                client.release(at)
            else:
                rows.append(exercise(client, query, i, 30))
    return rows


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--root", type=Path, required=True)
    cli.add_argument("--one-lsp", type=Path, required=True)
    cli.add_argument("--out", type=Path, required=True)
    cli.add_argument("--native", action="store_true", help="also run fresh clangd sessions per translation unit")
    cli.add_argument("--require-all", action="store_true", help="fail even on empty positives")
    args = cli.parse_args()
    plan = json.loads(PLAN.read_bytes())
    root = args.root.resolve()
    verify(root, plan)
    queries = plan["queries"]
    common = {"planSha256": checksum(PLAN), "revision": plan["revision"]}
    failed = False
    if args.native:
        version = subprocess.check_output(["clangd", "--version"], timeout=10, text=True).splitlines()[0]
        if version != plan["version"]:
            raise ValueError("expected " + plan["version"])
        cmd = ["clangd", "--background-index=false", "--enable-config=false", "-j=2",
               "--pch-storage=memory", "--log=error"]
        # clangd can suggest unrelated same-spelling names in inactive code
        # from other translation units it has seen. Start fresh per caller,
        # and disclose every change from the original selection.
        rows = []
        for _, subset in groupby(queries, lambda item: item["path"]):
            rows.extend(replay(root, cmd, "native", list(subset)))
        drift = []
        for i, (query, result) in enumerate(zip(queries, rows, strict=True)):
            if not exact(result, query["definition"]):
                drift.append(i)
            if "error" in result or result.get("malformed"):
                failed = True
        save(args.out / "native.json", {**common, "version": version, "replies": rows, "drift": drift})
        print(f"native verified {len(rows) - len(drift)} / {len(rows)}, changed indices {drift}", flush=True)
    for mode in ("onDemand", "preload"):
        rows = replay(root, [str(args.one_lsp.resolve()), "--stdio"], mode, queries)
        stats = assess(queries, rows)
        save(args.out / f"{mode}.json", {**common, "mode": mode, "binary": checksum(args.one_lsp),
                                         "summary": stats, "replies": rows})
        print(mode, {k: v for k, v in stats.items() if k != "failed"}, flush=True)
        if not safe(stats) or args.require_all and stats["unresolved"]:
            failed = True
    verify(root, plan)
    return int(failed)


if __name__ == "__main__":
    sys.exit(main())
