#!/usr/bin/env python3
"""Replay real calls that can have multiple source positions for one binding."""
import argparse
from hashlib import file_digest
from pathlib import Path
import signal
import sys

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent))
sys.path.insert(0, str(HERE.parent / "accuracy"))

from navigation.alternatives import CASES, EXCLUDED, PROFILES, inputs, scored, verify_record
from navigation.scoring import summary
from navigation.workspaces import read, token
from prepare import verify
from probes import point, save, session
from run import describe


def exercise(root, key, profile, args):
    binary = None if profile == "native" else args.one_lsp.resolve()
    info = describe(key, binary)
    server = {k: info[k] for k in ("version", "sha256") if k in info}
    rows, ungraded = [], []
    with session(root, key, args.out / "logs" / profile, binary,
                 mode=profile if binary else "onDemand") as client:
        cases = sorted(CASES[key] + EXCLUDED.get(key, []), key=lambda case: case["rank"])
        for case in cases:
            for site in [case["token"], *case.get("expected", [])]:
                read(root, site[:3], site[3])
            at = point(root, token(case["token"][:3]))
            client.open(at)
            reply = client.request("definition", at, 180)
            if "expected" in case:
                rows.append(scored(case, reply))
            else:
                ungraded.append({**case, "reply": reply})
    stats = summary(rows)
    record = {**inputs(key, profile, server), "rows": rows, "summary": stats}
    if ungraded:
        record["ungraded"] = ungraded
    save(args.out / profile / f"{key}.json", record)
    print(key, profile, stats, flush=True)
    if args.require_all:
        verify_record(record, key, profile, server)
    if binary:
        with binary.open("rb") as file:
            if file_digest(file, "sha256").hexdigest() != server["sha256"]:
                raise ValueError("binary changed during replay")


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--sources", type=Path, required=True)
    cli.add_argument("--one-lsp", type=Path)
    cli.add_argument("--out", type=Path, required=True)
    cli.add_argument("--profiles", nargs="+", choices=PROFILES, default=PROFILES)
    cli.add_argument("--projects", nargs="+", choices=CASES, default=list(CASES))
    cli.add_argument("--require-all", action="store_true", help="fail on missing, wrong or malformed answers")
    args = cli.parse_args()
    if set(args.profiles) - {"native"} and not args.one_lsp:
        cli.error("missing --one-lsp for the candidate")
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    for key in args.projects:
        root = (args.sources / key).resolve()
        if args.out.resolve().is_relative_to(root):
            cli.error("write results outside the source trees")
        verify(key, root)
        for profile in args.profiles:
            exercise(root, key, profile, args)
        verify(key, root)


if __name__ == "__main__":
    main()
