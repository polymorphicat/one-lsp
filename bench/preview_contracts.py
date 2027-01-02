"""Run the shared 25 editor checks for ten opt-in languages in a separate output directory.

The default is 120 edits cycling through three buffers. Use --distinct-edits for
unique fixed-width revisions. Both modes can write to the same output directory.
Each check is true for a pass, false for a failure or null for an unavailable operation.
Exit 1 means at least one language had fewer than 25 passes. Exit 2 means a run
did not complete.
"""
import argparse
import gzip
import hashlib
import json
from pathlib import Path
import re
import sys

from contracts import CHECKS, Case, Workload, run


def name_edits(source, name, replacement):
    """The paired fixtures contain only the named sites, including explicit imports."""
    edits = []
    for line, text in enumerate(source.split("\n")):
        for match in re.finditer(re.escape(name), text):
            start, end = (len(text[:offset].encode("utf-16-le")) // 2 for offset in match.span())
            span = {"start": {"line": line, "character": start}, "end": {"line": line, "character": end}}
            edits.append({"range": span, "newText": replacement})
    return edits


def exact_rename(result, expected, version):
    """Both open documents must have current versions and exactly the intended edits."""
    if not isinstance(result, dict) or "changes" in result:
        return False
    documents = result.get("documentChanges")
    if not isinstance(documents, list) or len(documents) != len(expected):
        return False
    remaining = expected.copy()
    for change in documents:
        if not isinstance(change, dict) or "kind" in change:
            return False
        doc = change.get("textDocument")
        if not isinstance(doc, dict) or type(doc.get("version")) is not int or doc["version"] != version:
            return False
        edits = change.get("edits")
        wanted = remaining.pop(doc.get("uri"), None)
        if not wanted or not isinstance(edits, list) or len(edits) != len(wanted):
            return False
        if any(edits.count(edit) != 1 for edit in wanted):
            return False
    return not remaining


class Preview(Workload):
    """Syntax-only diagnostics. A stray ')' on the use line must disappear after repair."""

    def __init__(self, case, other, *, prefix="#", completion=None, spacing=("(7)", "(  7  )"),
                 space_call=False, explicit_import=False):
        if space_call:
            spacing = (" 7", "    7")
        super().__init__(case, other, syntax_negative=True, prefix=prefix, completion=completion,
                         spacing=spacing)
        self.explicit_import = explicit_import

    def rename(self, client, request, use, decl, sources, version):
        name = self.case.symbol
        replacement = name + "d"
        expected = {uri: name_edits(text, name, replacement) for uri, text in sources.items()}
        caller, target = (at["textDocument"]["uri"] for at in (use, decl))
        if len(expected) != 2 or len(expected[target]) != 1 or len(expected[caller]) != 1 + self.explicit_import:
            raise ValueError("unexpected rename sites in fixture")
        prepared = [request("textDocument/prepareRename", at) for at in (use, decl)]
        checks = {"prepareRename": all(
            prep == {"placeholder": name, "range": expected[uri][-1]["range"]}
            for prep, uri in zip(prepared, (caller, target)))}
        disabled = 0
        for key, at, new in (("renameCaller", use, replacement), ("renameDeclaration", decl, replacement),
                             ("rejectInvalidName", use, "2xx invalid")):
            result = client.ask("textDocument/rename", {**at, "newName": new}, 60)
            error = client.last_error
            if error and error.get("code") != -32803:
                raise ValueError(f"textDocument/rename failed on {key}: {error.get('code')}")
            if result is None and error and error.get("message") == "rename requires a workspace source":
                disabled += 1
            if key == "rejectInvalidName":
                # A blanket refusal of every name cannot demonstrate validation.
                checks[key] = bool(result is None and error and checks["renameCaller"])
            else:
                checks[key] = not error and exact_rename(result, expected, version)
        # Older servers explicitly refuse every operation before name validation.
        if disabled == 3 and prepared == [None, None]:
            return dict.fromkeys(checks)
        return checks

    def formatting(self, edits, formatted, second):
        correct = bool(edits and formatted == self.case.code + "\n")
        return {"format": correct, "idempotent": correct and not second}


# All targets have a same-spelled declaration in an unrelated source. Where
# cross-file completion is outside the supported scope we complete a real local
# use instead. The navigation target stays the imported symbol throughout.
PREVIEWS = {
    "ruby": Preview(
        Case("scale", "lib/units.rb", "module Units\n  def self.scale(n)\n    n * 2\n  end\nend",
             "caller.rb", 'require_relative "lib/units"\nputs Units.scale(7)', "7)"),
        ("lib/archive.rb", "module Archive\n  def self.scale(n)\n    n * 3\n  end\nend")),
    "r": Preview(
        Case("scale.value", "R/units.R", "scale.value <- function(n) n * 2",
             "caller.R", 'source("R/units.R")\nreading <- scale.value(7)\nprint(reading)', "7)"),
        ("archive.r", "scale.value <- function(n) n * 3"), completion="reading"),
    "swift": Preview(
        Case("scale", "Sources/Units/Units.swift", "public func scale(_ n: Int) -> Int { n * 2 }",
             "Sources/App/Caller.swift", "import Units\n\nfunc result() -> Int {\n"
             "    let reading = Units.scale(7)\n    return reading + 1\n}", "7)",
             extra={"Package.swift": "// swift-tools-version: 5.9\nimport PackageDescription\n"
                    'let package = Package(name: "Meter", targets: [\n'
                    '    .target(name: "Units"), .target(name: "Archive"),\n'
                    '    .target(name: "App", dependencies: ["Units"])\n])'}),
        ("Sources/Archive/Archive.swift", "public func scale(_ n: Int) -> Int { n * 3 }"),
        prefix="//", completion="reading", spacing=("reading + 1", "reading+1")),
    # SQL uses a schema-qualified relation instead of a callee. The numeric
    # expression changes on distinct edits and the completion target is a CTE.
    "sql": Preview(
        Case("products", "catalog.sql", "CREATE TABLE shop.products (price INTEGER);",
             "query.sql", "WITH offers AS (SELECT p.price + 7 AS total FROM shop.products AS p)\n"
             "SELECT total FROM offers;", "7)"),
        ("archive.sql", "CREATE TABLE archive.products (price INTEGER);"),
        prefix="--", completion="offers", spacing=("p.price + 7", "p.price+7")),
    "powershell": Preview(
        Case("Convert-Reading", "lib/units.ps1", "function Convert-Reading($n) { $n * 2 }",
             "caller.ps1", '. "$PSScriptRoot/lib/units.ps1"\nConvert-Reading 7', "7 )"),
        ("archive.ps1", "function Convert-Reading($n) { $n * 3 }"), space_call=True),
    "perl": Preview(
        Case("scale", "lib/Meter/Units.pm", "package Meter::Units;\nuse v5.36;\nsub scale ($n) { $n * 2 }\n1;",
             "caller.pl", "use v5.36;\nuse lib 'lib';\nuse Meter::Units;\n"
             "my $reading = Meter::Units::scale(7);\nsay $reading;", "7)"),
        ("lib/Meter/Archive.pm", "package Meter::Archive;\nuse v5.36;\nsub scale ($n) { $n * 3 }\n1;"),
        spacing=("$reading = Meter", "$reading=Meter")),
    "elixir": Preview(
        Case("scale", "lib/units.ex", "defmodule Units do\n  def scale(n), do: n * 2\nend",
             "caller.exs", 'Code.require_file("lib/units.ex", __DIR__)\n'
             "reading = Units.scale(7)\nIO.puts(reading + 1)", "7)"),
        ("lib/archive.ex", "defmodule Archive do\n  def scale(n), do: n * 3\nend"),
        spacing=("reading + 1", "reading+1")),
    "haskell": Preview(
        Case("scale", "Units.hs", "module Units where\n\nscale n = n * 2",
             "Main.hs", "module Main where\nimport Units (scale)\n\nmain = print (scale 7)", "7)"),
        ("Archive.hs", "module Archive where\n\nscale n = n * 3"), prefix="--", space_call=True,
        explicit_import=True),
    "julia": Preview(
        Case("scale", "lib/units.jl", "module Units\nfunction scale(n)\n    n * 2\nend\nend",
             "caller.jl", 'include("lib/units.jl")\nreading = Units.scale(7)\nprintln(reading)', "7)"),
        ("archive.jl", "module Archive\nfunction scale(n)\n    n * 3\nend\nend"), completion="reading"),
    "clojure": Preview(
        Case("scale", "src/meter/units.clj", "(ns meter.units)\n(defn scale [n] (* n 2))",
             "src/meter/caller.clj", "(ns meter.caller (:require [meter.units :refer [scale]]))\n"
             "(def reading (scale 7))", "7)"),
        ("src/meter/archive.clj", "(ns meter.archive)\n(defn scale [n] (* n 3))"),
        prefix=";", space_call=True, explicit_import=True),
}


UNAVAILABLE = {
    "prepareRename": "Rename is disabled. Preparation returned null.",
    "renameCaller": "Rename is disabled. The call returned RequestFailed (-32803).",
    "renameDeclaration": "Rename is disabled. The call returned RequestFailed (-32803).",
    "rejectInvalidName": "Rename is disabled before name validation (-32803).",
}


def summarize(checks):
    if set(checks) != CHECKS:
        raise ValueError("incomplete editor workload")
    unavailable = {}
    failed = []
    for key, outcome in sorted(checks.items()):
        if outcome is False:
            failed.append(key)
        elif outcome is None and key in UNAVAILABLE:
            unavailable[key] = UNAVAILABLE[key]
        elif outcome is not True:
            raise ValueError(f"unexpected outcome for {key}")
    return {"passed": len(checks) - len(failed) - len(unavailable),
            "failed": failed, "unavailable": unavailable}


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--one-lsp", required=True, type=Path)
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--rounds", default=120, type=int)
    parser.add_argument("--distinct-edits", action="store_true")
    parser.add_argument("--languages", nargs="+", choices=PREVIEWS, default=list(PREVIEWS))
    args = parser.parse_args(argv)
    if args.rounds < 24 or args.rounds % 12:
        parser.error("use a multiple of 12, at least 24")
    args.out.mkdir(parents=True, exist_ok=True)
    binary = args.one_lsp.resolve()
    digest = hashlib.sha256(binary.read_bytes()).hexdigest()
    status = 0
    for language in args.languages:
        workload = PREVIEWS[language]
        try:
            row = run(language, binary, args.rounds, distinct=args.distinct_edits, workload=workload)
            summary = summarize(row["checks"])
            row.update(summary)
            failed, unavailable = summary["failed"], summary["unavailable"]
            detail = f" ({', '.join(failed)})" if failed else ""
            print(language, f"{summary['passed']}/{len(CHECKS)} passed, {len(failed)} failed{detail},"
                  f" {len(unavailable)} unavailable", flush=True)
            if failed or unavailable:
                status = max(status, 1)
        except (EOFError, OSError, TimeoutError, ValueError, KeyError, TypeError) as exc:
            print(f"{language} {type(exc).__name__}: {exc}", file=sys.stderr)
            row = {"checks": {}, "error": type(exc).__name__, "completed": False}
            status = 2
        row.update(language=language, sha256=digest, distinctEdits=args.distinct_edits,
                   navigationTarget=workload.case.symbol, completionTarget=workload.completion,
                   expectedRenameSites=2 + workload.explicit_import,
                   diagnosticMode="syntaxOnly", spacing=workload.spacing)
        path = args.out / (language + ".json")
        if args.distinct_edits:
            path.with_suffix(".json.gz").write_bytes(gzip.compress(
                json.dumps(row, separators=(",", ":")).encode(), mtime=0))
        else:
            path.write_text(json.dumps(row, indent=2) + "\n")
    return status


if __name__ == "__main__":
    sys.exit(main())
