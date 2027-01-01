#!/usr/bin/env python3
"""Replay edits on full project trees with only the caller open."""
import argparse
from hashlib import file_digest
from pathlib import Path
import signal
import sys
import tempfile
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation.replay import changed, opened, point, save, session, token
from navigation.repositories import (EXTRA, MODES, REPOS, SITES, STAGES, identity, methods, options,
                                     order, result, totals)
from navigation.sources import prefix
from accuracy.verification import mutation
from prepare import verify


def read(root, site, symbol):
    name, line, column = site
    path = (root / name).resolve()
    if not path.is_relative_to(root) or line < 0:
        raise ValueError(f"invalid site {site}")
    source = path.read_bytes().decode()
    text = source.split("\n")[line]
    start = len(prefix(text, column))
    if not text.startswith(symbol, start):
        raise ValueError(f"{site}: expected {symbol}")
    return source


def trial(root, key, mode, site, first, binary):
    lang = REPOS[key]["language"]
    query = {**token(site["site"]), "symbol": site["symbol"]}
    body = read(root, site["site"], site["symbol"])
    altered = mutation(body, query, 0)
    at = point(root, query)
    for m in methods(site):
        for target in site[m]:
            read(root, target, site["symbol"])
    rows = []
    fixture = SimpleNamespace(languages=[lang])
    with tempfile.TemporaryDirectory() as tmp:
        with session([str(binary), "--stdio"], root, tmp, fixture, options(key, mode)) as (client, caps):
            version = client.info["version"]
            opened(client, at, lang, body)
            for i, stage in enumerate(STAGES):
                if i:
                    changed(client, at, i + 1, altered if stage == "absent" else body)
                for method in order(site, first):
                    reply = (client.request(method, at, 180) if method in caps else
                             {"unsupported": True, "locations": []})
                    rows.append(result(site, first, stage, method, reply))
    return version, rows


def replay(root, key, mode, binary, digest):
    rows = []
    versions = set()
    for site in SITES[key]:
        for first in methods(site):
            version, checked = trial(root, key, mode, site, first, binary)
            versions.add(version)
            rows.extend(checked)
    version, = versions
    return {**identity(key, mode), "version": version, "executableSha256": digest, "rows": rows, **totals(rows)}


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--sources", type=Path, required=True)
    cli.add_argument("--extra-sources", type=Path, help="optional separate directory for the nine additional trees")
    cli.add_argument("--one-lsp", type=Path, required=True)
    cli.add_argument("--out", type=Path, required=True)
    cli.add_argument("--projects", nargs="+", choices=REPOS, default=list(REPOS))
    cli.add_argument("--modes", nargs="+", choices=MODES, default=MODES)
    args = cli.parse_args()
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    ok = True
    binary = args.one_lsp.resolve()
    with binary.open("rb") as stream:
        digest = file_digest(stream, "sha256").hexdigest()
    for key in args.projects:
        sources = args.extra_sources if args.extra_sources and key in EXTRA else args.sources
        root = sources.resolve() / key
        if args.out.resolve().is_relative_to(root):
            cli.error("write results outside the source trees")
        verify(key, root)
        for mode in args.modes:
            run = replay(root, key, mode, binary, digest)
            save(args.out / mode / f"{key}.json", run)
            stats = run["summary"]
            if stats.get("exact", 0) != stats["requests"]:
                ok = False
            print(mode, key, stats, flush=True)
        verify(key, root)
    raise SystemExit(0 if ok else 1)


if __name__ == "__main__":
    main()
