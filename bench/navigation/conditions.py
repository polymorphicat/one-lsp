#!/usr/bin/env python3
"""Probe two curl locations in the same session under three explicit C configurations."""
import argparse
import json
from pathlib import Path
import sys

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent))
from navigation.contrast import CASES, HTTP_ACTIVE, MODES, SITES, capture, compare, is_http_field, options, verify
from navigation.replay import binary_identity

# A macro defined as zero still counts as defined in #ifndef and defined(...).
CONFIGS = {
    "disabled": ["-UHAVE_GSSAPI", "-UCURL_DISABLE_FTP", HTTP_ACTIVE],
    "enabled": ["-DHAVE_GSSAPI=1", "-UCURL_DISABLE_FTP"],
    "ftp-disabled": ["-DHAVE_GSSAPI=1", "-DCURL_DISABLE_FTP=0", "-DCURL_DISABLE_HTTP=0"],
}
HTTP_STATUS = {"disabled": "active", "enabled": "unknown", "ftp-disabled": "inactive"}


def plan(config):
    if config not in CONFIGS:
        raise ValueError("unknown C configuration")
    inactive, = [c for c in CASES["c"] if c["kind"] == "inactive"]
    field, = [c for c in CASES["c"] if c["kind"] == "unused" and is_http_field("c", c)]
    if config == "enabled":
        target, = [s for s in SITES["c"] if s["symbol"] == inactive["symbol"]]
        caller = {**target, "kind": "use", "site": inactive["site"]}
    else:
        caller = inactive
    status = HTTP_STATUS[config]
    if status != "active":
        field = {**field, "kind": status, "definition": []}
    return [caller, field]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sources", required=True, type=Path)
    parser.add_argument("--one-lsp", required=True, type=Path)
    parser.add_argument("--out", required=True, type=Path)
    args = parser.parse_args()
    root = args.sources.resolve() / "c"
    if args.out.resolve().is_relative_to(root):
        parser.error("write results outside the tested project")
    binary = args.one_lsp.resolve()
    identity = binary_identity(binary)
    verify("c", root)
    records = []
    for config, flags in CONFIGS.items():
        cases = plan(config)
        for mode in MODES:
            settings = {**options("c", mode), "fallbackFlags": flags}
            for result in capture(root, "c", mode, binary, identity, cases, settings=settings):
                verdict = compare(result["expected"], result["reply"])["status"]
                print(config, mode, result["site"], result["method"], verdict, flush=True)
                records.append(dict(result, configuration=config, verdict=verdict))
    verify("c", root)
    if identity != binary_identity(binary):
        raise ValueError("server changed during C settings replay")
    if len(records) != 30:
        raise ValueError("expected 30 C settings observations")
    args.out.parent.mkdir(parents=True, exist_ok=True)
    args.out.write_text(json.dumps(records, indent=2) + "\n", encoding="utf-8")
    return int(any(r["verdict"] != "exact" for r in records))


if __name__ == "__main__":
    raise SystemExit(main())
