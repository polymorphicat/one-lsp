#!/usr/bin/env python3
"""Run handwritten navigation contracts over stdio without an editor."""
import argparse
from contextlib import closing, contextmanager
from hashlib import file_digest
import json
import os
from pathlib import Path
import signal
import sys
import tempfile
from unittest.mock import patch

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent))
sys.path.insert(0, str(HERE.parent / "accuracy"))

from probes import Probe, point, save
from bench import Client
from large import changed, opened
from navigation.contracts import (CASES, MODES, SESSIONS, fingerprint, isolated, manifest, mutation,
                                  options_for, revision, session_identity, stages, totals)
from navigation.scoring import compare, passed
from navigation.sources import METHODS as COMMANDS


class NavigationClient(Probe):
    # Probe normally injects settings for large projects. These small fixtures
    # use only their own initialization options.
    ask = Client.ask


def token(site):
    return dict(zip(("path", "line", "character"), site))


def prepare(root, files):
    (root / ".git").mkdir()
    for name, source in files.items():
        path = root / name
        path.parent.mkdir(exist_ok=True, parents=True)
        path.write_bytes(source.encode("utf-8"))


def request(client, fixture, providers, stage, query, timeout):
    source = fixture.tokens[query.at]
    at = point(client.root, token(source))
    available = query.method in providers
    reply = (client.request(query.method, at, timeout) if available
             else {"locations": [], "unsupported": True})
    return {
        "method": query.method, "at": query.at, "label": query.label,
        "stage": stage, "site": source, "advertised": available,
        "reply": reply, **compare(fixture.expected(query), reply),
    }


def document_language(source, default):
    if source.endswith((".kt", ".kts")):
        return "kotlin"
    if source.endswith((".cmake", "CMakeLists.txt")):
        return "cmake"
    if source.endswith("pom.xml"):
        return "xml"
    return default


def execute(client, fixture, providers, *, timeout=60, first=None):
    result = []
    for stage, queries in stages(fixture, first).items():
        if stage != "source":
            edit = mutation(fixture)
            src = fixture.tokens[edit.at]
            at = point(client.root, token(src))
            changed(client, at, 2 if stage == "absent" else 3, revision(fixture, stage)[src[0]])
        for query in queries:
            # Open just the callers. Previously unopened definitions must work.
            source, _, _ = fixture.tokens[query.at]
            site = point(client.root, token(fixture.tokens[query.at]))
            uri = site["textDocument"]["uri"]
            if uri not in client.documents:
                language = document_language(source, fixture.languages[0])
                opened(client, site, language, fixture.files[source])
                client.documents.add(uri)
            result.append(request(client, fixture, providers, stage, query, timeout))
    return result


def initialize(client, fixture, options, kind="workspace"):
    capabilities = {m: {"linkSupport": True} for m in COMMANDS if m != "references"}
    capabilities["references"] = {}
    pinned = "gitBlobs" in options
    roots = {"rootUri": None} if pinned else {"rootUri": client.root.as_uri(), "workspaceFolders": [client.folder]}
    init = client.ask("initialize", {
        **roots, "processId": os.getpid(), "initializationOptions": options,
        "capabilities": {
            "general": {"positionEncodings": ["utf-16"]},
            "textDocument": capabilities, "workspace": {"workspaceFolders": True},
        },
    }, 120)
    if not init or client.last_error:
        raise RuntimeError(("initialize", client.last_error))
    client.send(method="initialized", params={})
    caps = init["capabilities"]
    fields = ("indexMode", "oneLspSnapshotFiles", "oneLspGitBlobs", "referenceCoverageVersion")
    features = caps.get("experimental", {})
    client.negotiated = {k: features[k] for k in fields if k in features}
    if client.negotiated != session_identity(kind, options["indexMode"]):
        raise ValueError(f"unexpected {kind} session or mode: {client.negotiated}")
    if caps.get("positionEncoding", "utf-16") != "utf-16":
        raise ValueError("expected UTF-16 positions")
    client.info = init.get("serverInfo", {})
    client.lang = fixture.languages[0]
    client.documents = set()
    return [m for m in COMMANDS if caps.get(m + "Provider") not in (False, None)]


@contextmanager
def session(command, root, temp, fixture, options, kind="workspace"):
    """Start exactly one client with isolated user state and no project downloads."""
    isolated = {
        "HOME": temp, "XDG_CACHE_HOME": temp + "/cache", "XDG_DATA_HOME": temp + "/data",
        "XDG_CONFIG_HOME": temp + "/config", "ONE_LSP_INDEX_CACHE": temp + "/index",
        "GOPROXY": "off", "CARGO_NET_OFFLINE": "true", "GOTELEMETRY": "off",
    }
    with patch.dict(os.environ, isolated), (Path(temp) / "stderr").open("wb") as log:
        with closing(NavigationClient(command, root, log, monitor=False)) as client:
            client.native_key = None
            advertised = initialize(client, fixture, options, kind)
            yield client, advertised


def binary_stamp(path):
    stat = Path(path).stat()
    return (stat.st_dev, stat.st_ino, stat.st_size, stat.st_mtime_ns, stat.st_ctime_ns)


def binary_identity(path):
    stamp = binary_stamp(path)
    with Path(path).open("rb") as binary:
        digest = file_digest(binary, "sha256").hexdigest()
    if stamp != binary_stamp(path):
        raise ValueError("server changed while hashing")
    return stamp, digest


def run_case(key, command, options, output, ready=None, *, first=None, kind="workspace", identity=None):
    # A full run starts hundreds of fresh processes with the same binary.
    # Hash it at both ends and check its identity around each case.
    stamp, executable = identity or binary_identity(command[0])
    if stamp != binary_stamp(command[0]):
        raise ValueError("server changed before replay")
    fixture = CASES[key]
    rows, blobs = [], {}
    pinned = kind == "pinned"
    if kind != "workspace":
        command = [*command, "--snapshot"]
    # A pinned revision cannot receive didOpen or didChange. Use a new checkout
    # and process per revision, including the restored version of the input.
    for stage, queries in (stages(fixture, first) if pinned else {"source": []}).items():
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp).resolve() / "project"
            root.mkdir()
            files = revision(fixture, stage)
            prepare(root, files)
            settings = options
            if pinned:
                blobs[stage] = manifest(files)
                settings = {**options, "snapshotRootUri": root.as_uri(), "gitBlobs": blobs[stage],
                            "referenceCoverageVersion": 1}
            with session(command, root, temp, fixture, settings, kind) as (client, caps):
                if ready is not None:
                    ready(client, fixture)
                if rows and (version != client.info.get("version") or advertised != caps):
                    raise ValueError("server changed across revisions")
                advertised, version, negotiated = caps, client.info.get("version"), client.negotiated
                if pinned:
                    rows.extend(request(client, fixture, caps, stage, query, 60) for query in queries)
                else:
                    rows = execute(client, fixture, caps, first=first)
            for name, source in files.items():
                if (root / name).read_bytes() != source.encode("utf-8"):
                    raise ValueError(f"modified fixture: {name}")
    if stamp != binary_stamp(command[0]):
        raise ValueError("server changed during replay")
    data = {
        "key": key, "version": version, "session": kind, "blobs": blobs or None,
        "advertised": advertised, "negotiated": negotiated,
        "caseSha256": fingerprint(key), "executableSha256": executable,
        "options": options, "first": first, **totals(rows), "rows": rows,
    }
    save(output / (key + ".json"), data)
    print(key, data["summary"], flush=True)
    return data


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--one-lsp", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--cases", nargs="+", choices=CASES, default=list(CASES))
    parser.add_argument("--session", choices=SESSIONS, default="workspace")
    parser.add_argument("--mode", choices=MODES, default="onDemand")
    parser.add_argument("--fresh", action="store_true", help="repeat every pre-edit query as the only request in a fresh process")
    parser.add_argument("--require-all", action="store_true", help="also fail on unadvertised commands")
    args = parser.parse_args()
    if len(set(args.cases)) != len(args.cases):
        parser.error("a fixture cannot appear twice")
    command = [str(args.one_lsp.resolve()), "--stdio"]
    identity = binary_identity(command[0])
    all_rows, initial = [], []
    for key in args.cases:
        options = options_for(key, args.mode)
        data = run_case(key, command, options, args.out, kind=args.session, identity=identity)
        all_rows.extend(data["rows"])
        if args.fresh:
            for attempt in isolated(CASES[key]):
                data = run_case(key, command, options, args.out / "first" / attempt,
                                first=attempt, kind=args.session, identity=identity)
                initial.extend(data["rows"])
    if identity != binary_identity(command[0]):
        raise ValueError("server changed during replay")
    save(args.out / "summary.json", totals(all_rows))
    if initial:
        save(args.out / "first" / "summary.json", totals(initial))
    print(json.dumps({**totals(all_rows), "first": totals(initial)}, indent=2))
    return int(not passed(all_rows + initial, args.require_all))


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    raise SystemExit(main())
