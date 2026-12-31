"""Check additional calls and negative controls against known declarations on warm indexes."""
import argparse
import json
import os
import re
from pathlib import Path
from urllib.parse import unquote, urlsplit

from bench import Client, matches
from large import CASES, budget, initialize, inputs, opened, state

# These are call-site samples with explicit names and import constraints, not
# a language parser or a claim of exhaustive reference counts.
RULES = {
    "java": ("*.java", r"\bUtils\.(sleep)\(", r"(?m)^(?:import org\.apache\.kafka\.common\.utils\.Utils|package org\.apache\.kafka\.common\.utils);"),
    "ts": ("*.ts", r"(?<![.\w])(clamp)\(", r"(?m)^import \{[^}]*\bclamp\b[^}]*\} from ['\"][^'\"]*/numbers\.js['\"]"),
    "js": ("*.js", r"(?<![.\w])(propertyAccess)\(", r'const propertyAccess = require\("[^"]*/util/propertyAccess"\)'),
    "go": ("*.go", r"\bvalidation\.(IsValidPortNum)\(", r'(?m)^\s*"k8s.io/apimachinery/pkg/util/validation"$'),
    "kt": ("*.kt", r'\b(parseHeaderValue)\((?:\w+|"(?:[^"\\]|\\.)*")\)', r'(?m)^(?:import io\.ktor\.http\.(?:\*|parseHeaderValue)|package io\.ktor\.http)$'),
    # Exclude the implementation, "int curlx_uztosi(size_t uznum)".
    "c": ("*.c", r"\b(curlx_uztosi)\((?!\s*size_t\b)", r'(?m)^#\s*include\s+"warnless\.h"'),
    "cpp": ("*.cc", r"absl::base_internal::(StrError)\(", ""),
    "sync": ("list.rs", r"\bblock::(start_index)\(", r"use crate::sync::mpsc::block::"),
}
NEGATIVE = {"ts": r"EditorFloatOption\.(clamp)\(", "java": r"\bThread\.(sleep)\("}


def candidates(name, root):
    glob, call, required = RULES[name]
    for path in sorted(root.rglob(glob)):
        if path.is_symlink() or "vendor" in path.relative_to(root).parts:
            continue
        text = path.read_text(encoding="utf-8", errors="replace")
        tests = []
        if re.search(required, text):
            tests.append((True, re.compile(call)))
        if name in NEGATIVE:
            tests.append((False, re.compile(NEGATIVE[name])))
        if not tests:
            continue
        for number, line in enumerate(text.split("\n")):
            if line.lstrip().startswith(("//", "/*", "* ")):
                continue
            for expected, pattern in tests:
                for m in pattern.finditer(line):
                    column = len(line[:m.start(1)].encode("utf-16-le")) // 2
                    yield expected, path.relative_to(root).as_posix(), number, column


def describe(hit, root):
    path = Path(unquote(urlsplit(hit["uri"]).path))
    return [str(path.relative_to(root)) if path.is_relative_to(root) else "external",
            hit["range"]["start"]["line"] + 1, hit["range"]["start"]["character"] + 1]


def audit(c, case, name, points, row):
    initialize(c, case["language"], "one", "onDemand")
    original, _, source, use, decl = inputs(c.root, case)
    opened(c, use, case["language"], original)
    c.ask("textDocument/definition", use, 120)
    raw = c.ask("textDocument/diagnostic", {"textDocument": use["textDocument"]}, 120)
    row["baseline"] = [{"line": d["range"]["start"]["line"] + 1, "code": d.get("code")}
                       for d in raw["items"]][:20]
    opened(c, decl, case["language"], source)
    refs = c.ask("textDocument/references", {**decl, "context": {"includeDeclaration": False}}, 240) or []
    row["returned"] = len(refs)
    row["points"] = []
    for expected, path, line, col in points:
        at = {"textDocument": {"uri": (c.root / path).as_uri()},
              "position": {"line": line, "character": col}}
        defs = c.ask("textDocument/definition", at, 30) or []
        actual = matches(defs, decl)
        row["points"].append({
            "expected": expected, "at": [path, line + 1, col + 1],
            "definition": actual, "reverse": matches(refs, at),
            **({"otherTargets": [describe(d, c.root) for d in defs[:2]]} if actual != expected else {}),
        })
    row["loaded"] = state(c)["loaded"]
    if name == "sync":
        row["returnedLocations"] = [describe(d, c.root) for d in refs]
    for positive, key in [(True, "positive"), (False, "negative")]:
        cases = [r for r in row["points"] if r["expected"] == positive]
        row[key] = [len(cases), sum(r["definition"] for r in cases), sum(r["reverse"] for r in cases)]
    print(name, row["positive"], row["negative"], row["baseline"][:3], flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--one", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--cache", type=Path, help="Existing per-project cache directories from large.py")
    parser.add_argument("--projects", nargs="+", default=list(RULES), choices=list(RULES))
    args = parser.parse_args()
    out = args.out.resolve()
    out.mkdir(parents=True, exist_ok=False)
    with (out / "audit.jsonl").open("x") as results:
        for name in args.projects:
            root = args.sources.resolve() / name
            case = CASES["rs" if name == "sync" else name]
            cache = (args.cache or out).resolve() / f"{name}-one-1/cache"
            os.environ["ONE_LSP_INDEX_CACHE"] = str(cache)
            points = list(candidates(name, root))
            row = {"project": name}
            with (out / (name + ".log")).open("wb") as log:
                c = Client([str(args.one.resolve()), "--stdio"], root, log)
                try:
                    with budget(c, row):
                        audit(c, case, name, points, row)
                finally:
                    c.close()
            row["maxProcesses"] = c.sample.count
            print(json.dumps(row), file=results, flush=True)
