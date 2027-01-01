#!/usr/bin/env python3
"""Run handwritten navigation contracts over stdio without an editor."""
import argparse
from contextlib import closing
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
from navigation.contracts import CASES, MODES, edits, fingerprint, options_for
from navigation.scoring import by_operation, compare, passed, summary

COMMANDS = ("definition", "declaration", "typeDefinition", "implementation", "references")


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


def execute(client, fixture, providers, *, timeout=60):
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
    for query in fixture.queries:
        source, _, _ = fixture.tokens[query.at]
        site = point(client.root, token(fixture.tokens[query.at]))
        uri = site["textDocument"]["uri"]
        if uri not in client.documents:
            language = "kotlin" if source.endswith(".kt") else fixture.languages[0]
            opened(client, site, language, fixture.files[source])
            client.documents.add(uri)
        one(query)

    # The wrong spelling exists on another type. Finding it is a false jump.
    if "unused" in fixture.tokens:
        source, line, col = fixture.tokens["call"]
        text = fixture.files[source]
        lines = text.splitlines(keepends=True)
        prefix = lines[line].encode("utf-16-le")[:col * 2].decode("utf-16-le")
        rest = lines[line][len(prefix):]
        if not rest.startswith(("draw(", "Draw(")):
            raise ValueError(f"no baseline method at {source}:{line}")
        lines[line] = prefix + ("Erase" if rest[0] == "D" else "erase") + rest[4:]
        at = point(client.root, token(fixture.tokens["call"]))
        for version, (stage, query) in enumerate(edits(fixture), start=2):
            changed(client, at, version, "".join(lines) if stage == "absent" else text)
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


def run_case(key, command, options, output, ready=None):
    fixture = CASES[key]
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp).resolve() / "project"
        root.mkdir()
        prepare(root, fixture)
        isolated = {
            "HOME": temp, "XDG_CACHE_HOME": temp + "/cache", "XDG_DATA_HOME": temp + "/data",
            "XDG_CONFIG_HOME": temp + "/config", "ONE_LSP_INDEX_CACHE": temp + "/index",
            "GOPROXY": "off", "CARGO_NET_OFFLINE": "true", "GOTELEMETRY": "off",
            "ULSP_NO_UPDATE_CHECK": "1",
        }
        with patch.dict(os.environ, isolated), (Path(temp) / "stderr").open("wb") as log:
            with closing(NavigationClient(command, root, log, monitor=False)) as client:
                client.native_key = None
                advertised = initialize(client, fixture, options)
                if ready is not None:
                    ready(client, fixture)
                rows = execute(client, fixture, advertised)
                version = client.info.get("version")
        for name, source in fixture.files.items():
            if (root / name).read_bytes() != source.encode("utf-8"):
                raise ValueError(f"modified fixture: {name}")
    with Path(command[0]).open("rb") as binary:
        executable = file_digest(binary, "sha256").hexdigest()
    data = {
        "key": key, "version": version, "advertised": advertised,
        "caseSha256": fingerprint(key), "executableSha256": executable,
        "options": options, "summary": summary(rows), "byOperation": by_operation(rows), "rows": rows,
    }
    save(output / (key + ".json"), data)
    print(key, data["summary"], flush=True)
    return data


def settled(client, fixture):
    """Universal LSP offers a readiness barrier. It must cover this workspace."""
    result = client.ask("ulsp/settle", {"timeoutMs": 60000}, 120)
    if (client.last_error or not result or not result.get("settled")
            or len(result.get("folders", [])) != 1
            or result["folders"][0].get("uri", "").rstrip("/") != client.root.as_uri()):
        raise RuntimeError(("unfinished workspace", result, client.last_error))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    choose = parser.add_mutually_exclusive_group(required=True)
    choose.add_argument("--one-lsp", type=Path)
    choose.add_argument("--universal-lsp", type=Path, help="path to the ulsp executable")
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--cases", nargs="+", choices=CASES, default=list(CASES))
    parser.add_argument("--mode", choices=MODES, default="onDemand")
    parser.add_argument("--require-all", action="store_true", help="also fail on unadvertised commands")
    args = parser.parse_args()
    if args.universal_lsp and args.mode != "onDemand":
        parser.error("--mode is a One LSP initialization option")
    if len(set(args.cases)) != len(args.cases):
        parser.error("a fixture cannot appear twice")
    all_rows = []
    for key in args.cases:
        if args.one_lsp:
            command = [str(args.one_lsp.resolve()), "--stdio"]
            options = options_for(key, args.mode)
            ready = None
        else:
            command = [str(args.universal_lsp.resolve()), "serve", "--lsp", "--no-daemon"]
            options, ready = {}, settled
        data = run_case(key, command, options, args.out, ready)
        all_rows.extend(data["rows"])
    totals = {"summary": summary(all_rows), "byOperation": by_operation(all_rows)}
    save(args.out / "summary.json", totals)
    print(json.dumps(totals, indent=2))
    return int(not passed(all_rows, args.require_all))


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    raise SystemExit(main())
