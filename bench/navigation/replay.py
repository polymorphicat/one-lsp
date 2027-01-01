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
from navigation.contracts import (CASES, MODES, edited_text, edits, fingerprint, first_request,
                                  mutation, options_for, totals)
from navigation.scoring import compare, passed
from navigation.sources import METHODS as COMMANDS, PROJECTS


class NavigationClient(Probe):
    # Probe normally injects settings for large projects. These small fixtures
    # use only their own initialization options.
    ask = Client.ask


def token(site):
    return dict(zip(("path", "line", "character"), site))


def prepare(root, fixture):
    (root / ".git").mkdir()
    for name, source in fixture.files.items():
        path = root / name
        path.parent.mkdir(exist_ok=True, parents=True)
        path.write_bytes(source.encode("utf-8"))


def execute(client, fixture, providers, *, timeout=60, first=None):
    result = []

    def one(query, stage="source"):
        source = fixture.tokens[query.at]
        at = point(client.root, token(source))
        available = query.method in providers
        reply = (client.request(query.method, at, timeout) if available
                 else {"locations": [], "unsupported": True})
        result.append({
            "method": query.method, "at": query.at, "label": query.label,
            "stage": stage, "site": source, "advertised": available,
            "reply": reply, **compare(fixture.expected(query), reply),
        })

    # Open just the callers. Previously unopened definitions must work.
    queries = [first_request(fixture, first)] if first else fixture.queries
    for query in queries:
        source, _, _ = fixture.tokens[query.at]
        site = point(client.root, token(fixture.tokens[query.at]))
        uri = site["textDocument"]["uri"]
        if uri not in client.documents:
            language = "kotlin" if source.endswith((".kt", ".kts")) else fixture.languages[0]
            opened(client, site, language, fixture.files[source])
            client.documents.add(uri)
        one(query)

    # The wrong spelling exists on another type. Finding it is a false jump.
    if first:
        return result
    edit = mutation(fixture)
    if edit:
        source = fixture.tokens[edit.at]
        at = point(client.root, token(source))
        changed(client, at, 2, edited_text(fixture, edit))
        for stage, query in edits(fixture):
            if stage == "restored":
                changed(client, at, 3, fixture.files[source[0]])
            one(query, stage)
    return result


def initialize(client, fixture, options):
    capabilities = {m: {"linkSupport": True} for m in COMMANDS if m != "references"}
    capabilities["references"] = {}
    init = client.ask("initialize", {
        "processId": os.getpid(), "rootUri": client.root.as_uri(),
        "workspaceFolders": [client.folder], "initializationOptions": options,
        "capabilities": {
            "general": {"positionEncodings": ["utf-16"]},
            "textDocument": capabilities, "workspace": {"workspaceFolders": True},
        },
    }, 120)
    if not init or client.last_error:
        raise RuntimeError(("initialize", client.last_error))
    client.send(method="initialized", params={})
    caps = init["capabilities"]
    if caps.get("positionEncoding", "utf-16") != "utf-16":
        raise ValueError("expected UTF-16 positions")
    client.info = init.get("serverInfo", {})
    client.lang = fixture.languages[0]
    client.documents = set()
    return [m for m in COMMANDS if caps.get(m + "Provider") not in (False, None)]


@contextmanager
def session(command, root, temp, fixture, options):
    """Start exactly one client with isolated user state and no project downloads."""
    isolated = {
        "HOME": temp, "XDG_CACHE_HOME": temp + "/cache", "XDG_DATA_HOME": temp + "/data",
        "XDG_CONFIG_HOME": temp + "/config", "ONE_LSP_INDEX_CACHE": temp + "/index",
        "GOPROXY": "off", "CARGO_NET_OFFLINE": "true", "GOTELEMETRY": "off",
    }
    with patch.dict(os.environ, isolated), (Path(temp) / "stderr").open("wb") as log:
        with closing(NavigationClient(command, root, log, monitor=False)) as client:
            client.native_key = None
            advertised = initialize(client, fixture, options)
            yield client, advertised


def run_case(key, command, options, output, ready=None, *, first=None):
    fixture = CASES[key]
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp).resolve() / "project"
        root.mkdir()
        prepare(root, fixture)
        with session(command, root, temp, fixture, options) as (client, advertised):
            if ready is not None:
                ready(client, fixture)
            rows = execute(client, fixture, advertised, first=first)
            version = client.info.get("version")
        for name, source in fixture.files.items():
            if (root / name).read_bytes() != source.encode("utf-8"):
                raise ValueError(f"modified fixture: {name}")
    with Path(command[0]).open("rb") as binary:
        executable = file_digest(binary, "sha256").hexdigest()
    data = {
        "key": key, "version": version, "advertised": advertised,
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
    parser.add_argument("--mode", choices=MODES, default="onDemand")
    parser.add_argument("--fresh", action="store_true", help="also run each source method first in a new process")
    parser.add_argument("--require-all", action="store_true", help="also fail on unadvertised commands")
    args = parser.parse_args()
    if len(set(args.cases)) != len(args.cases):
        parser.error("a fixture cannot appear twice")
    command = [str(args.one_lsp.resolve()), "--stdio"]
    all_rows, initial = [], []
    for key in args.cases:
        options = options_for(key, args.mode)
        data = run_case(key, command, options, args.out)
        all_rows.extend(data["rows"])
        if args.fresh and key in PROJECTS:
            for method in COMMANDS:
                data = run_case(key, command, options, args.out / "first" / method, first=method)
                initial.extend(data["rows"])
    save(args.out / "summary.json", totals(all_rows))
    if initial:
        save(args.out / "first" / "summary.json", totals(initial))
    print(json.dumps({**totals(all_rows), "first": totals(initial)}, indent=2))
    return int(not passed(all_rows + initial, args.require_all))


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    raise SystemExit(main())
