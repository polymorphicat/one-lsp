"""Check outcomes of the same edit sequence in every built-in language."""
import argparse
import gzip
import hashlib
import json
import os
from contextlib import closing
from pathlib import Path
import sys
import tempfile
from unittest.mock import patch

sys.path.insert(1, str(Path(__file__).resolve().parents[1] / "integration" / "benchmark"))
from bench import Client, matches, open_case, point
from features import edited, rename_result
from large import opened
from fixtures import CASES, Case
from semantic_memory import stable_index

# Keep the historical benchmark suite intact. The new languages use the same
# two-file call and the exact same checks, including complementary negatives.
CASES = {
    **CASES,
    "groovy": Case(
        "scale", "src/main/groovy/demo/Greeter.groovy",
        "package demo\nclass Greeter { static int scale(int n) { return n * 2 } }",
        "src/main/groovy/demo/App.groovy",
        "package demo\nimport groovy.transform.CompileStatic\n"
        "@CompileStatic\nclass App { static int run() { return Greeter.scale(7) } }"),
    "zig": Case("scale", "helper.zig", "pub fn scale(n: i32) i32 { return n * 2; }",
                "caller.zig", 'const helper = @import("helper.zig");\npub fn result() i32 { return helper.scale(7); }'),
    "lua": Case("scale", "helper.lua", "local M = {}\nfunction M.scale(n) return n * 2 end\nreturn M",
                "caller.lua", "local helper = require('helper')\nlocal value = helper.scale(7)", "7 +"),
    "dart": Case("scale", "helper.dart", "int scale(int n) => n * 2;",
                 "caller.dart", "import 'helper.dart';\nint result() => scale(7);"),
}

# Shell and Lua have a syntax negative. Their positive calls have no static
# parameter annotation. Other cases pass a string to a numeric parameter.
SYNTAX = {"shellscript", "lua"}
CHECKS = frozenset("""
    definition valid decoyIndexed uniqueTarget noMissingName callerRestored noDeletedTarget targetRestored
    references outline search hover prepareRename renameCaller renameDeclaration rejectInvalidName
    completion format idempotent negative recovered repeat stableIndex diskUnchanged oneProcess
""".split())


def decoy(language, case):
    """Same public spelling in a different, unimported file or namespace."""
    name = "unrelated/" + case.target
    text = case.declaration
    if language in ("java", "kotlin", "scala", "groovy"):
        name = case.target.replace("/demo/", "/unrelated/")
        text = text.replace("package demo", "package unrelated")
    elif language in ("csharp", "php"):
        text = text.replace("namespace Demo", "namespace Unrelated")
    elif language == "cpp":
        text = "namespace unrelated { " + text + " }"
    return name, text


def single_definition(result, expected):
    values = result if isinstance(result, list) else [result]
    if len(values) != 1 or not matches(values, expected):
        return False
    location = values[0]
    span = location.get("targetSelectionRange") or location["range"]
    return span["start"] == expected["position"]


def distinct_edit(caller, language, i, *, prefix=None):
    """Change the argument and keep each source version unique but equal in length."""
    if caller.count("7") != 1:
        raise ValueError("expected a single numeric argument")
    if prefix is None:
        prefix = {"python": "#", "shellscript": "#", "lua": "--"}.get(language, "//")
    return caller.replace("7", str(1 + i % 3)) + f"{prefix} revision {i:08d}\n"


class Workload:
    """Fixture-specific parts of the editor sequence. Defaults keep the original 17 cases."""

    def __init__(self, case, other, *, syntax_negative, prefix=None, completion=None,
                 spacing=("(7)", "(  7  )")):
        self.case = case
        self.other = other
        self.syntax_negative = syntax_negative
        self.completion = completion or case.symbol
        self.prefix = prefix
        self.spacing = spacing

    @classmethod
    def standard(cls, language, case):
        spacing = (" 7", "    7") if language == "shellscript" else ("(7)", "(  7  )")
        return cls(case, decoy(language, case), syntax_negative=language in SYNTAX, spacing=spacing)

    def rename(self, client, request, use, decl, sources, version):
        name = self.case.symbol
        prep = request("textDocument/prepareRename", use)
        checks = {"prepareRename": bool(prep and prep.get("placeholder") == name)}
        for label, at in (("renameCaller", use), ("renameDeclaration", decl)):
            result = request("textDocument/rename", {**at, "newName": name + "d"})
            checks[label] = rename_result(result, sources, name, version=version) == "hit"
        client.ask("textDocument/rename", {**use, "newName": "2xx invalid"})
        checks["rejectInvalidName"] = bool(client.last_error)
        return checks

    def formatting(self, edits, formatted, second):
        expected = self.case.symbol + self.spacing[0]
        return {"format": bool(edits and expected in formatted), "idempotent": not second}


def contract(client, language, case, rounds, *, distinct=False, workload=None):
    startup = {"side": "one"}
    use, decl, _ = open_case(client, language, case, startup, 60, editing=True)
    if workload is not None and client.last_error:
        raise ValueError(f"textDocument/definition failed: {client.last_error.get('code')}")
    workload = workload or Workload.standard(language, case)
    uri = use["textDocument"]["uri"]
    target = decl["textDocument"]["uri"]
    name = case.symbol
    caller = case.code + "\n"
    sources = {uri: caller, target: case.declaration + "\n"}
    version = 1
    checks = {"definition": "firstDefinitionMs" in startup}

    def request(method, params):
        reply = client.ask(method, params, 60)
        if client.last_error:
            raise ValueError(f"{method} failed: {client.last_error.get('code')}")
        return reply

    def change(text):
        nonlocal version
        version += 1
        client.send(method="textDocument/didChange", params={
            "textDocument": {"uri": uri, "version": version}, "contentChanges": [{"text": text}]})

    def problems():
        report = request("textDocument/diagnostic", {"textDocument": {"uri": uri}})
        if report.get("kind") != "full" or report.get("version") != version:
            raise ValueError("missing full report for current version")
        return [item for item in report["items"] if item.get("severity", 1) == 1 or item.get("code") == "syntax"]

    def definition():
        return request("textDocument/definition", use)

    def target_change(revision, text):
        client.send(method="textDocument/didChange", params={
            "textDocument": {"uri": target, "version": revision}, "contentChanges": [{"text": text}]})

    checks["valid"] = not problems()
    other, body = workload.other
    location = point((client.root / other).as_uri(), body, name)
    opened(client, location, language, body + "\n")
    checks["decoyIndexed"] = any(name in item["name"] for item in
                                 request("textDocument/documentSymbol", {"textDocument": location["textDocument"]}) or [])
    checks["uniqueTarget"] = single_definition(definition(), decl)
    change((name + "Absent").join(caller.rsplit(name, 1)))
    checks["noMissingName"] = definition() in (None, [])
    change(caller)
    checks["callerRestored"] = single_definition(definition(), decl)
    target_change(2, "")
    checks["noDeletedTarget"] = definition() in (None, [])
    target_change(3, sources[target])
    checks["targetRestored"] = single_definition(definition(), decl)
    checks["references"] = matches(request("textDocument/references", {
        **decl, "context": {"includeDeclaration": False}}), use)
    docs = request("textDocument/documentSymbol", {"textDocument": {"uri": target}})
    checks["outline"] = any(name in entry["name"] for entry in docs or [])
    found = request("workspace/symbol", {"query": name})
    checks["search"] = any(name in item["name"] and matches(item["location"], decl)
                           for item in found or [] if "range" in item.get("location", {}))
    hover = request("textDocument/hover", use)
    checks["hover"] = bool(hover and hover.get("contents"))
    checks.update(workload.rename(client, request, use, decl, sources, version))
    completion = workload.completion
    prefix = completion[:3]
    truncated = prefix.join(caller.rsplit(completion, 1))
    change(truncated)
    where = point(uri, truncated, prefix)
    where["position"]["character"] += len(prefix)
    suggestion = request("textDocument/completion", {**where, "context": {"triggerKind": 1}})
    items = suggestion.get("items") if isinstance(suggestion, dict) else suggestion
    checks["completion"] = any(item.get("filterText") == completion or item["label"].split("(")[0].strip() == completion
                               for item in items or [])
    spaced = caller.replace(*workload.spacing)
    change(spaced)
    params = {"textDocument": {"uri": uri}, "options": {"tabSize": 4, "insertSpaces": True}}
    edits = request("textDocument/formatting", params)
    formatted = edited(spaced, edits or [])
    change(formatted)
    checks.update(workload.formatting(edits, formatted, request("textDocument/formatting", params)))
    change(case.broken())
    errors = problems()
    line = use["position"]["line"]
    checks["negative"] = any(item["range"]["start"]["line"] <= line <= item["range"]["end"]["line"] and
                             (item.get("code") == "syntax") == workload.syntax_negative for item in errors)
    change(caller)
    checks["recovered"] = not problems()
    samples = []
    wrong = 0
    for i in range(1, rounds + 1):
        change(distinct_edit(caller, language, i, prefix=workload.prefix) if distinct else caller + "\n" * (i % 3))
        if not single_definition(definition(), decl):
            wrong += 1
        if i == 1 or i % 4 == 0:
            status = request("oneLsp/status", {"includeMemory": True})
            memory = status["processMemory"]
            samples.append({"iteration": i, "files": status["loaded"],
                            "index": status["indexMemory"][language]["estimatedBytes"],
                            "rss": memory.get("rssBytes"), "live": memory["goLastGCLiveBytes"],
                            "gc": memory["gcCycles"]})
            if distinct:
                samples[-1]["rustHeap"] = memory["rustHeapBytes"]
    checks["repeat"] = wrong == 0
    checks["stableIndex"] = stable_index(samples)
    checks["diskUnchanged"] = ((client.root / case.caller).read_text() == caller and
                               (client.root / case.target).read_text() == sources[target])
    return {"checks": checks, "editCycles": rounds, "wrongTargets": wrong,
            "diagnostics": [d.get("code") for d in errors], "samples": samples}


def run(language, binary, rounds, *, distinct=False, workload=None):
    case = workload.case if workload is not None else CASES[language]
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp) / "project"
        other, body = workload.other if workload is not None else decoy(language, case)
        for file, source in {case.target: case.declaration, case.caller: case.code, other: body, **case.extra}.items():
            path = root / file
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(source + "\n", encoding="utf-8")
        with patch.dict(os.environ, {"ONE_LSP_INDEX_CACHE": str(Path(tmp) / "cache")}):
            with (Path(tmp) / "stderr").open("wb") as log:
                with closing(Client([str(binary), "--stdio"], root, log)) as client:
                    row = contract(client, language, case, rounds, distinct=distinct, workload=workload)
                if workload is not None:
                    row["checks"]["diskUnchanged"] &= (root / other).read_text(encoding="utf-8") == body + "\n"
                row["peakProcesses"] = client.sample.count
                row["checks"]["oneProcess"] = client.sample.count == 1
                row["peakRssMiB"] = round(client.sample.peak / 2**20, 2)
                return row


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--one-lsp", required=True, type=Path)
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--rounds", default=24, type=int)
    parser.add_argument("--distinct-edits", action="store_true",
                        help="vary the argument and use a unique source revision per change")
    parser.add_argument("--languages", nargs="+", choices=CASES, default=list(CASES))
    args = parser.parse_args()
    if args.rounds < 24 or args.rounds % 12:
        parser.error("use a multiple of 12, at least 24")
    args.out.mkdir(parents=True, exist_ok=True)
    binary = args.one_lsp.resolve()
    digest = hashlib.sha256(binary.read_bytes()).hexdigest()
    failed = False
    for language in args.languages:
        try:
            result = run(language, binary, args.rounds, distinct=args.distinct_edits)
            if args.distinct_edits:
                result["distinctEdits"] = True
        except (EOFError, OSError, TimeoutError, ValueError, KeyError, TypeError) as exc:
            print(f"{language} {type(exc).__name__}: {exc}", file=sys.stderr)
            result = {"checks": {"completed": False}, "error": type(exc).__name__}
        result.update(language=language, sha256=digest)
        path = args.out / (language + ".json")
        if args.distinct_edits:
            path.with_suffix(".json.gz").write_bytes(gzip.compress(
                json.dumps(result, separators=(",", ":")).encode(), mtime=0))
        else:
            path.write_text(json.dumps(result, indent=2) + "\n")
        misses = sorted(k for k in CHECKS if not result["checks"].get(k))
        print(language, ", ".join(misses) if misses else "passed", flush=True)
        failed |= bool(misses)
    return int(failed)


if __name__ == "__main__":
    sys.exit(main())
