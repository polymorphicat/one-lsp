#!/usr/bin/env python3
"""Replay additional cross-file uses and independent negative controls on locked trees."""
import argparse
from itertools import groupby
import json
from pathlib import Path
import signal
import sys
import tempfile
from types import SimpleNamespace

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent))
from navigation.replay import binary_identity, binary_stamp
from navigation.repositories import MODES, REPOS, SITES, options
from navigation.scoring import compare
from navigation.sources import METHODS
from navigation.workspaces import opened, point, read, session, token, verify

CASES = json.loads((HERE / "contrast.json").read_bytes())
HTTP_FIELD = "trailers_bytes_sent"
HTTP_ACTIVE = "-UCURL_DISABLE_HTTP"


def is_http_field(key, case):
    return key == "c" and case["symbol"] == HTTP_FIELD


def valid_position(site):
    if not isinstance(site, list) or len(site) != 3:
        return False
    path, line, column = site
    return (isinstance(path, str) and path and not path.startswith("/") and "\\" not in path
            and all(part not in ("", ".", "..") for part in path.split("/"))
            and all(type(n) is int and 0 <= n < 2**31 for n in (line, column)))


def operations(case):
    return [name for name in METHODS if name in case]


def validate(key, rows, *, conditional=False):
    """The list of oracles is independent of all server replies."""
    if not rows:
        raise ValueError(f"{key}: empty case selection")
    seen = {tuple(s["site"]) for s in SITES[key]}
    for case in rows:
        if not isinstance(case, dict) or not valid_position(case.get("site")):
            raise ValueError(f"{key}: invalid origin")
        source = tuple(case["site"])
        methods = operations(case)
        if source in seen or set(case) != {"site", "kind", "symbol", *methods}:
            raise ValueError(f"{key}: duplicate site or unexpected keys")
        seen.add(source)
        if not isinstance(case["symbol"], str) or not case["symbol"].strip() or "definition" not in methods:
            raise ValueError(f"{key}: missing spelling or oracle")
        for name in methods:
            if not isinstance(case[name], list) or not all(valid_position(site) for site in case[name]):
                raise ValueError(f"{key}: malformed expected location")
            targets = list(map(tuple, case[name]))
            if len(set(targets)) != len(targets):
                raise ValueError(f"{key}: duplicate expected location")
        if case["kind"] == "use":
            if any(not case[m] or any(p[0] == source[0] for p in case[m]) for m in methods):
                raise ValueError(f"{key}: expected a cross-file use")
        elif case["kind"] == "comment":
            if set(methods) != {"definition", "declaration", "references"} or any(case[m] for m in methods):
                raise ValueError(f"{key}: invalid comment control")
        elif conditional and is_http_field(key, case) and case["kind"] in ("inactive", "unknown"):
            if set(methods) != {"definition", "references"} or any(case[m] for m in methods):
                raise ValueError(f"{key}: non-active HTTP field must have no targets")
        elif case["kind"] == "inactive":
            if key != "c" or set(methods) != {"definition", "declaration", "implementation"} or any(case[m] for m in methods):
                raise ValueError(f"{key}: expected a disabled compilation branch")
        elif case["kind"] == "unused":
            if set(methods) != {"definition", "references"} or case["definition"] != [case["site"]] or case["references"]:
                raise ValueError(f"{key}: expected the definition itself and no other uses")
        else:
            raise ValueError(f"{key}: unrecognized sample kind")


def expectations(key, mode, digest, rows, *, settings=None):
    project = REPOS[key]
    for case in rows:
        for method in operations(case):
            record = {
                "scope": "real", "language": project["language"], "project": project["repo"],
                "revision": project["revision"], "site": case["site"], "method": method,
                "kind": case["kind"], "stage": "source", "mode": mode, "session": "workspace",
                "expected": case[method], "serverSha256": digest, "evidence": "contrast-" + key,
            }
            if settings is not None:
                record["fallbackFlags"] = settings["fallbackFlags"]
            elif is_http_field(key, case):
                record["fallbackFlags"] = [HTTP_ACTIVE]
            if method == "references":
                record["includeDeclaration"] = False
            yield record


def run(root, key, mode, binary, digest, rows, *, settings=None):
    language = REPOS[key]["language"]
    fixture = SimpleNamespace(languages=[language])
    bodies = {}
    for case in rows:
        site, spelling = case["site"], case["symbol"]
        bodies[site[0]] = read(root, site, spelling)
        for method in operations(case):
            for target in case[method]:
                read(root, target, spelling)
    plan = expectations(key, mode, digest, rows, settings=settings)
    # A default C query must not inherit the HTTP field's explicit build flags.
    # A conditions run supplies one configuration for both sites in one session.
    for flags, group in groupby(plan, key=lambda record: record.get("fallbackFlags")):
        config = settings or options(key, mode)
        if flags is not None:
            config = {**config, "fallbackFlags": list(flags)}
        with tempfile.TemporaryDirectory() as tmp:
            with session([str(binary), "--stdio"], root, tmp, fixture, config) as (client, caps):
                for data in group:
                    at = point(root, token(data["site"]))
                    path = data["site"][0]
                    if path not in client.documents:
                        opened(client, at, language, bodies[path])
                        client.documents.add(path)
                    method = data["method"]
                    reply = (client.request(method, at, 180) if method in caps else
                             {"unsupported": True, "locations": []})
                    yield {**data, "reply": reply}


def capture(root, key, mode, binary, identity, rows, *, settings=None):
    """Refuse incomplete, duplicate or changed observations before saving the batch."""
    validate(key, rows, conditional=settings is not None)
    stamp, digest = identity
    if binary_stamp(binary) != stamp:
        raise ValueError("server changed before contrast replay")
    planned = [json.dumps(r, sort_keys=True) for r in expectations(key, mode, digest, rows, settings=settings)]
    records = list(run(root, key, mode, binary, digest, rows, settings=settings))
    if binary_stamp(binary) != stamp:
        raise ValueError("server changed during contrast replay")
    if len(records) != len(planned):
        raise ValueError(f"{key}: wrong number of contrast replies")
    for record, expected in zip(records, planned, strict=True):
        request = {k: v for k, v in record.items() if k != "reply"}
        if json.dumps(request, sort_keys=True) != expected or not isinstance(record.get("reply"), dict):
            raise ValueError(f"{key}: missing, repeated or changed contrast observation")
    return records


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--one-lsp", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--projects", nargs="+", choices=REPOS, default=list(REPOS))
    parser.add_argument("--modes", nargs="+", choices=MODES, default=MODES)
    parser.add_argument("--kinds", nargs="+", choices=("use", "comment", "unused", "inactive"))
    args = parser.parse_args()
    if any(len(set(seq)) != len(seq) for seq in (args.projects, args.modes, args.kinds or ())):
        parser.error("duplicate selector")
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    binary = args.one_lsp.resolve()
    identity = binary_identity(binary)
    pending = {}
    success = True
    for key in args.projects:
        root = args.sources.resolve() / key
        if args.out.resolve().is_relative_to(root):
            parser.error("write results outside the tested repositories")
        rows = [case for case in CASES[key] if not args.kinds or case["kind"] in args.kinds]
        if not rows:
            parser.error(f"no matching controls for {key}")
        validate(key, rows)
        verify(key, root)
        for mode in args.modes:
            dest = args.out / mode / (key + ".jsonl")
            records = capture(root, key, mode, binary, identity, rows)
            pending[dest] = records
            exact = 0
            for data in records:
                score = compare(data["expected"], data["reply"])
                if score["status"] == "exact":
                    exact += 1
                else:
                    print(key, mode, data["method"], data["site"], score, flush=True)
            print(key, mode, f"{exact}/{len(records)} exact", flush=True)
            success &= exact == len(records)
        verify(key, root)
    if identity != binary_identity(binary):
        raise ValueError("server changed during contrast replay")
    for dest, records in pending.items():
        dest.parent.mkdir(parents=True, exist_ok=True)
        with dest.open("w", encoding="utf-8") as output:
            for data in records:
                output.write(json.dumps(data, separators=(",", ":")) + "\n")
    return int(not success)


if __name__ == "__main__":
    raise SystemExit(main())
