#!/usr/bin/env python3
"""Open reference positions in a fresh server and check their definitions."""
import argparse
import gzip
from hashlib import sha256
import json
from pathlib import Path

from probes import HERE, PROJECTS, point, save, session
from run import describe, validate
from score import summarize
from verification import reference_probes, review_probes, roundtrip_probes


def replay(args, key):
    data = (args.plans / f"{key}.json").read_bytes()
    root = (args.sources / key).resolve()
    plan = json.loads(data)
    identity = {"planSha256": sha256(data).hexdigest(), "sourceSha256": validate(root, key, plan)}
    folder = args.out
    native, one = [json.loads(gzip.decompress((folder / "raw" / f"{key}-{side}.json.gz").read_bytes()))
                   for side in ("native", "one")]
    scores = summarize(plan, native, one)
    server = describe(key, None)
    if any(scores[k] != v for k, v in identity.items()) or server["version"] != scores["native"]["version"]:
        raise ValueError(f"{key}: different inputs or native version")
    probes = reference_probes(plan["queries"], native["replies"], one["replies"])
    print(key, "additional locations", len(probes), flush=True)
    check(folder, root, key, scores, identity, server, probes, "reverse")
    binary = args.one_lsp or args.roundtrip
    if binary:
        candidate = describe(key, binary)
        if candidate["sha256"] != scores["one"]["sha256"]:
            raise ValueError(f"{key}: different candidate binaries")
        check(folder, root, key, scores, identity, candidate, probes, "reverse-one", binary)
    if args.roundtrip:
        # The native Groovy control can fail a references request. Check
        # all reported locations separately without changing its raw score.
        probes = roundtrip_probes(plan["queries"], one["replies"])
        check(folder, root, key, scores, identity, candidate, probes, "roundtrip-one", binary)
        check(folder, root, key, scores, identity, server, probes, "roundtrip-native")


def check(folder, root, key, scores, identity, server, probes, mode, binary=None):
    replies = []
    if probes:
        with session(root, key, folder / "logs" / mode, binary) as client:
            previous = None
            for probe in probes:
                site = probe["site"]
                path = (root / site["path"]).resolve()
                if not path.is_relative_to(root) or not path.is_file():
                    raise ValueError(f"{key}: reference outside pinned project")
                target = point(root, site)
                if previous and previous["textDocument"] != target["textDocument"]:
                    client.release(previous)
                client.open(target)
                replies.append({"probe": probe, "reply": client.request("definition", target, scores["timeout"])})
                previous = target

    result = review_probes(probes, replies)
    archive = {**identity, "server": server, "one": scores["one"], "replies": replies}
    path = folder / mode / f"{key}.json.gz"
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(gzip.compress(json.dumps(archive, separators=(",", ":")).encode(), mtime=0))
    save(folder / mode / f"{key}.json", result)
    print(key, mode, result, flush=True)
    if binary and result["confirmed"] != result["total"]:
        raise ValueError(f"{key}: a reference did not resolve to the original declaration")


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--plans", type=Path, default=HERE / "plans")
    cli.add_argument("--sources", required=True, type=Path)
    cli.add_argument("--out", required=True, type=Path, help="accuracy output with both sets of raw replies")
    cli.add_argument("--projects", nargs="+", choices=PROJECTS, default=list(PROJECTS))
    cli.add_argument("--one-lsp", type=Path, help="also check extra locations in a fresh One LSP")
    cli.add_argument("--roundtrip", type=Path, help="also verify every returned reference on both sides using this One LSP")
    options = cli.parse_args()
    if options.roundtrip and options.one_lsp and options.roundtrip.resolve() != options.one_lsp.resolve():
        cli.error("supply the same executable to --one-lsp and --roundtrip")
    for name in options.projects:
        replay(options, name)
