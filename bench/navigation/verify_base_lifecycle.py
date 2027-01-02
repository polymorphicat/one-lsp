#!/usr/bin/env python3
"""Replay saved-index and editor-isolation checks on the original seventeen language engines."""
import argparse
import asyncio
from contextlib import closing
from hashlib import file_digest, sha256
import json
from pathlib import Path
import platform
import re
import signal
import sqlite3
import sys
from tempfile import TemporaryDirectory

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation.cases import definition, fixture, refs
from navigation.sources import Mutation, Project, prefix
from navigation.verify_lifecycle import Binding, Failure, MIB, MODES, edited_text, lifecycle, require


# One public definition and two independent calls. The edit invalidates only
# the first call. Each case is self-contained, with no external dependencies.
CASES = {
    "go": {
        "palette.go": "package paint\nfunc «target»Tint(n int) int { return n + 1 }",
        "canvas.go": "package paint\nfunc First() int { return «call»Tint(1) }\nfunc Second() int { return «other»Tint(2) }",
    },
    "java": {
        "Palette.java": "package paint;\nclass Palette { static int «target»tint(int n) { return n + 1; } }",
        "Canvas.java": "package paint;\nclass Canvas {\n int a = Palette.«call»tint(1);\n int b = Palette.«other»tint(2);\n}",
    },
    "kotlin": {
        "Palette.kt": "package paint\nfun «target»tint(n: Int): Int = n + 1",
        "Canvas.kt": "package paint\nval a = «call»tint(1)\nval b = «other»tint(2)",
    },
    "typescript": {
        "palette.ts": "export function «target»tint(n: number) { return n + 1; }",
        "canvas.ts": 'import * as ink from "./palette";\nconst a = ink.«call»tint(1);\nconst b = ink.«other»tint(2);',
    },
    "javascript": {
        "palette.js": "export function «target»tint(n) { return n + 1; }",
        "canvas.js": 'import * as ink from "./palette.js";\nconst a = ink.«call»tint(1);\nconst b = ink.«other»tint(2);',
    },
    "python": {
        "palette.py": "def «target»tint(n):\n    return n + 1",
        "canvas.py": 'import palette\nprint("🎨", palette.«call»tint(1))\nb = palette.«other»tint(2)',
    },
    "c": {
        "palette.h": "#pragma once\nstatic inline int «target»tint(int n) { return n + 1; }",
        "canvas.c": '#include "palette.h"\nint first(void) { return «call»tint(1); }\nint second(void) { return «other»tint(2); }',
    },
    "cpp": {
        "palette.hpp": "#pragma once\nnamespace ink { inline int «target»tint(int n) { return n + 1; } }",
        "canvas.cpp": '#include "palette.hpp"\nint a = ink::«call»tint(1);\nint b = ink::«other»tint(2);',
    },
    "rust": {
        "palette.rs": "pub fn «target»tint(n: i32) -> i32 { n + 1 }",
        "main.rs": "mod palette;\nfn main() {\n    let _a = palette::«call»tint(1);\n    let _b = palette::«other»tint(2);\n}",
    },
    "csharp": {
        "Palette.cs": "namespace Paint;\npublic static class Palette { public static int «target»Tint(int n) => n + 1; }",
        "Canvas.cs": "namespace Paint;\nclass Canvas {\n int a = Palette.«call»Tint(1);\n int b = Palette.«other»Tint(2);\n}",
    },
    "php": {
        "Palette.php": "<?php namespace Paint;\nfunction «target»tint($n) { return $n + 1; }",
        "Canvas.php": "<?php namespace Paint;\n$a = «call»tint(1);\n$b = «other»tint(2);",
    },
    "shellscript": {
        "palette.sh": '«target»tint() { echo "$1"; }',
        "canvas.sh": "#!/bin/bash\nsource ./palette.sh\n«call»tint 1\n«other»tint 2",
    },
    "scala": {
        "Palette.scala": "package paint\nobject Palette { def «target»tint(n: Int): Int = n + 1 }",
        "Canvas.scala": "package paint\nobject Canvas {\n val a = Palette.«call»tint(1)\n val b = Palette.«other»tint(2)\n}",
    },
    "zig": {
        "palette.zig": "pub fn «target»tint(n: i32) i32 { return n + 1; }",
        "canvas.zig": 'const ink = @import("palette.zig");\npub const a = ink.«call»tint(1);\npub const b = ink.«other»tint(2);',
    },
    "lua": {
        "palette.lua": "local M = {}\nfunction M.«target»tint(n) return n + 1 end\nreturn M",
        "canvas.lua": 'local ink = require("palette")\nlocal a = ink.«call»tint(1)\nlocal b = ink.«other»tint(2)',
    },
    "dart": {
        "palette.dart": "int «target»tint(int n) => n + 1;",
        "canvas.dart": "import 'palette.dart';\nfinal a = «call»tint(1);\nfinal b = «other»tint(2);",
    },
    "groovy": {
        "Palette.groovy": "package paint\nclass Palette { static int «target»tint(int n) { return n + 1 } }",
        "Canvas.groovy": "package paint\nclass Canvas {\n int first() { return Palette.«call»tint(1) }\n int second() { return Palette.«other»tint(2) }\n}",
    },
}


class BaseBinding(Binding):
    """Build independent range oracles from reviewed UTF-16 token markers."""

    def __init__(self, language):
        marked = CASES[language]
        self.language, self.target, self.call = language, "target", "call"
        self.uses = ("call", "other")
        spec = fixture((language,), marked, [definition(self.call, self.target), refs(self.target, *self.uses)])
        self.provider, self.caller = (spec.tokens[key][0] for key in (self.target, self.call))
        require(self.caller != self.provider and spec.tokens["other"][0] == self.caller
                and spec.tokens["other"][1] != spec.tokens["call"][1], "expected two separate cross-file uses")
        self.ranges = {}
        words = set()
        for tag, (file, line, col) in spec.tokens.items():
            text = spec.files[file].splitlines()[line]
            spelling = re.match(r"[A-Za-z_][A-Za-z0-9_]*", text[len(prefix(text, col)):])[0]
            words.add(spelling)
            self.ranges[tag] = (file, line, col, line, col + len(spelling))
        require(len(words) == 1, "calls must spell the declared name")
        edit = Mutation(self.call, words.pop(), "absentTint", ("definition",))
        fingerprint = json.dumps([language, marked, edit.after], sort_keys=True).encode()
        self.project = Project(spec.languages, spec.files, spec.tokens, spec.queries, edit, sha256(fingerprint).hexdigest())
        self.mutant = edited_text(self.project, edit)


def check_store(path, expected):
    """After the three servers exit, check the actual DB without reading source payloads."""
    require(path.is_file() and not path.is_symlink(), "missing SQLite index")
    with closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True, timeout=2)) as db:
        require(db.execute("PRAGMA quick_check").fetchall() == [("ok",)], "SQLite quick check failed")
        count, distinct, nonempty = db.execute(
            "SELECT count(*), count(DISTINCT key), sum(length(value)>0) FROM records").fetchone()
    require(count == distinct == nonempty == expected, "unexpected SQLite record count or empty record")
    return {"quickCheck": True, "records": count}


async def run(args, report):
    binary = args.one_lsp.resolve(strict=True)
    with binary.open("rb") as stream:
        report["executableSha256"] = file_digest(stream, "sha256").hexdigest()
    for language in args.languages:
        binding = BaseBinding(language)
        for mode in args.modes:
            row = {"language": language, "mode": mode, "caseSha256": binding.project.digest, "stage": "setup",
                   "verifiedRequests": 0, "verifiedEmpty": 0, "checkpoints": {}, "cleanExits": 0}
            report["runs"].append(row)
            try:
                with TemporaryDirectory() as name:
                    root = Path(name).resolve()
                    async with asyncio.timeout(args.case_timeout):
                        await lifecycle(binary, root, binding, row, args.rounds, args.max_rss_growth_mib * MIB)
                    row["stage"] = "sqlite"
                    # Initial revisions plus saved provider and the caller changed on disk at restart.
                    db = root / "state" / "one_lsp_index_cache" / "index-v1.sqlite3"
                    row["sqlite"] = check_store(db, len(binding.project.files) + 2)
                    require(row["cleanExits"] == 3, "missing clean shutdown")
                row["stage"] = "passed"
            except Exception as exc:
                row["failure"] = str(exc) if isinstance(exc, Failure) else type(exc).__name__
            print(language, mode, row["stage"], row.get("failure", ""), flush=True)
    report["passed"] = all(row["stage"] == "passed" for row in report["runs"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--one-lsp", required=True, type=Path)
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--languages", choices=CASES, nargs="+", default=tuple(CASES))
    parser.add_argument("--modes", choices=MODES, nargs="+", default=MODES)
    parser.add_argument("--rounds", type=int, default=24)
    parser.add_argument("--case-timeout", type=int, default=90)
    parser.add_argument("--max-rss-growth-mib", type=int, default=32)
    args = parser.parse_args()
    if (args.rounds < 8 or min(args.case_timeout, args.max_rss_growth_mib) < 1
            or any(len(values) != len(set(values)) for values in (args.languages, args.modes))):
        parser.error("use unique selectors, at least eight rounds and positive limits")
    report = {"passed": False, "system": platform.system(), "machine": platform.machine(),
              "python": platform.python_version(), "rounds": args.rounds, "caseTimeoutSeconds": args.case_timeout,
              "maxRssGrowthMiB": args.max_rss_growth_mib, "runs": []}
    try:
        asyncio.run(run(args, report))
    except (Exception, KeyboardInterrupt) as error:
        report["failure"] = type(error).__name__
    args.out.parent.mkdir(parents=True, exist_ok=True)
    args.out.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    return int(not report["passed"])


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    raise SystemExit(main())
