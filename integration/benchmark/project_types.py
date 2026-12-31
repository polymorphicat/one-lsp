"""Compare unsaved edits at pinned real call sites, including a cache restart."""
import argparse
import json
import os
import tempfile
from pathlib import Path
from unittest.mock import patch

from bench import Client
from large import NATIVE, changed, diagnostic, initialize, opened, state
from prepare_edits import PROJECTS
from project_edits import checked_source, stage


# Keep the fixture strings small. Only the in-memory document is changed.
CASES = {
    "php": ("src/Monolog/Handler/SyslogUdp/UdpSocket.php",
            "Utils::substr($line, 0, $chunkSize)",
            'Utils::substr(length: "oops", string: $line, start: 0)',
            "Utils::substr(length: null, string: $line, start: 0)", "php.argument"),
    "csharp": ("tests/Dapper.Tests/Providers/SqliteTests.cs",
               "SqlMapper.GetCachedSQL()",
               'SqlMapper.GetCachedSQL(ignoreHitCountAbove: "oops")',
               "SqlMapper.GetCachedSQL(ignoreHitCountAbove: 4)", "CS1503"),
    "python": ("src/flask/cli.py",
               "show_server_banner(debug, info.app_import_path)",
               "show_server_banner(debug, 42)",
               "show_server_banner(debug, None)", "reportArgumentType"),
    "c": ("cJSON.c", "parse_hex4(first_sequence + 2)",
          "parse_hex4(23)", "parse_hex4(first_sequence)", "native.argument"),
}


def probe(client, lang, native, phase):
    info = initialize(client, lang, "native" if native else "one", "onDemand", editing=True)
    pull = bool(info["capabilities"].get("diagnosticProvider"))
    path, call, broken, fixed, code = CASES[lang]
    original = checked_source(client.root, path).decode("utf-8-sig")
    line = original[:original.index(call)].count("\n")
    row = {"language": lang, "revision": PROJECTS[lang]["revision"], "path": path,
           "line": line + 1, "phase": phase, "steps": {}}
    point = {"textDocument": {"uri": (client.root / path).as_uri()},
             "position": {"line": line, "character": 0}}
    steps = [("original", call), ("broken", broken), ("fixed", fixed),
             ("brokenAgain", broken), ("reverted", call)]
    opened(client, point, lang, original)
    # OmniSharp schedules the first analysis on a document change. clangd
    # can coalesce a no-op change and only publish the didOpen version.
    first_version = 2 if native and lang == "csharp" else 1
    for version, (step, replacement) in enumerate(steps, start=first_version):
        if version > 1:
            changed(client, point, version, original.replace(call, replacement, 1))
        result = diagnostic(client, point, pull, version, 75 if native else 15, want=replacement == broken)
        if result is None:
            raise TimeoutError(f"{phase} {path} {step}: missing diagnostics")
        row["steps"][step] = {k: result[k] for k in ("fileErrors", "lineErrors", "types", "versioned")}
    if not native:
        status = state(client)
        row.update({k: status[k] for k in ("rssMiB", "cache", "loaded")})
    print(json.dumps(row), flush=True)
    # Unrestored external packages can produce unrelated native diagnostics.
    # Compare only the selected line and require exactly one new type error.
    for step, result in row["steps"].items():
        expected = int(step in ("broken", "brokenAgain"))
        if result["lineErrors"] != expected or len(result["types"]) != expected:
            raise AssertionError(f"{phase} {path}:{line+1} {step}: {result}")
        if not native and expected and result["types"] != [code]:
            raise AssertionError(f"{phase} expected {code}")
    if phase == "restart" and not row["cache"].get("hits"):
        raise AssertionError(f"{path}: no cache hits on restart")


def run(args, lang, native):
    with tempfile.TemporaryDirectory() as tmp, tempfile.TemporaryFile() as log:
        root = Path(tmp) / lang
        stage(lang, args.sources / lang, root, native)
        command = ([part.replace("{root}", str(root)) for part in NATIVE[lang]]
                   if native else [str(args.one.resolve()), "--stdio"])
        env = {"ONE_LSP_CACHE": str(Path(tmp) / "cache"),
               "ONE_LSP_INDEX_CACHE": str(Path(tmp) / "index"), "XDG_CACHE_HOME": tmp}
        with patch.dict(os.environ, env):
            for phase in (["native"] if native else ["cold", "restart"]):
                client = Client(command, root, log)
                try:
                    probe(client, lang, native, phase)
                finally:
                    client.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--one", type=Path, required=True)
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--languages", nargs="+", choices=list(CASES), default=list(CASES))
    parser.add_argument("--native", action="store_true", help="also probe the native servers in native.json")
    args = parser.parse_args()
    for lang in args.languages:
        run(args, lang, False)
        if args.native:
            run(args, lang, True)


if __name__ == "__main__":
    main()
