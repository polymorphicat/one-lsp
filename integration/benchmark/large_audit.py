"""Check additional calls and negative controls against known declarations on warm indexes."""
import argparse
import json
import os
import re
from pathlib import Path
from urllib.parse import unquote, urlsplit

from bench import Client, matches
from large import (CASES, NATIVE, budget, declaration, flags_for, initialize, inputs,
                   locations, navigation, open_body, opened, state)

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


def audit(c, case, name, points, row, profile="configured", side="one", mode="onDemand"):
    flags = flags_for(case, profile)
    split = flags is not None
    lang = case["language"]
    info = initialize(c, lang, side, mode, flags=flags)
    data = inputs(c.root, case)
    original, _, _, use, target = data
    source, decl = declaration(c.root, case, data)
    inactive = set()
    if split:
        row["navigation"] = navigation(c.root, data, decl, flags, profile)
        inactive = {tuple(at) for at in case["inactive"][profile]}
        open_body(c, case, data)
    opened(c, use, lang, original)
    c.ask("textDocument/definition", use, 120)
    if info["capabilities"].get("diagnosticProvider") not in (None, False):
        raw = c.ask("textDocument/diagnostic", {"textDocument": use["textDocument"]}, 120)
        row["baseline"] = [{"line": d["range"]["start"]["line"] + 1, "code": d.get("code")}
                           for d in raw["items"]][:20]
    opened(c, decl, lang, source)
    seen = {p["textDocument"]["uri"] for p in [use, target, decl]}

    def references():
        result = c.ask("textDocument/references", {**decl, "context": {"includeDeclaration": False}}, 240)
        if c.last_error:
            raise ValueError("reference request failed")
        return result or []

    # With no background index, references can only include parsed callers.
    # Query the identical open caller set before the reverse lookup on both sides.
    refs = None if split else references()
    row["points"] = []
    for expected, path, line, col in points:
        uri = (c.root / path).as_uri()
        at = {"textDocument": {"uri": uri}, "position": {"line": line, "character": col}}
        cursor = [path, line + 1, col + 1]
        if split and uri not in seen:
            opened(c, at, lang, (c.root / path).read_text(encoding="utf-8"))
            seen.add(uri)
        defs = c.ask("textDocument/definition", at, 90) or []
        if split:
            if c.last_error:
                raise ValueError("definition request failed")
            declarations = c.ask("textDocument/declaration", at, 90)
            if c.last_error:
                raise ValueError("declaration request failed")
            active = tuple(cursor) not in inactive
            definition_sites = locations(c.root, defs)
            declaration_sites = locations(c.root, declarations)
            nav = row["navigation"]
            row["points"].append({
                "at": cursor, "expected": expected and active, "active": active,
                "definitionTargets": definition_sites, "declarationTargets": declaration_sites,
                "definition": definition_sites == [nav["definition"]] if active else bool(definition_sites),
                "declaration": declaration_sites == [nav["declaration"]] if active else bool(declaration_sites),
            })
        else:
            actual = matches(defs, target)
            row["points"].append({
                "expected": expected, "at": cursor,
                "definition": actual, "reverse": matches(refs, at),
                **({"otherTargets": [describe(d, c.root) for d in defs[:2]]} if actual != expected else {}),
            })
    if split:
        if inactive - {tuple(point["at"]) for point in row["points"]}:
            raise ValueError("missing pinned inactive callers")
        refs = references()
        row["returnedLocations"] = locations(c.root, refs)
        for point in row["points"]:
            point["reverse"] = point["at"] in row["returnedLocations"]
    row["returned"] = len(refs)
    if side == "one":
        row["loaded"] = state(c)["loaded"]
    if name == "sync":
        row["returnedLocations"] = [describe(d, c.root) for d in refs]
    for positive, key in [(True, "positive"), (False, "negative")]:
        cases = [r for r in row["points"] if r["expected"] == positive]
        row[key] = [len(cases), sum(r["definition"] for r in cases), sum(r["reverse"] for r in cases)]
        if split:
            row[key + "Declarations"] = sum(r["declaration"] for r in cases)
    print(name, row["positive"], row["negative"], row.get("baseline", [])[:3], flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--one", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--cache", type=Path, help="Existing per-project cache directories from large.py")
    parser.add_argument("--side", choices=["one", "native"], default="one")
    parser.add_argument("--mode", choices=["onDemand", "preload"], default="onDemand")
    parser.add_argument("--profile", choices=["configured", "default"], default="configured")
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
            row = {"project": name, "side": args.side, "revision": case["revision"],
                   "mode": args.mode if args.side == "one" else "native"}
            command = ([str(args.one.resolve()), "--stdio"] if args.side == "one" else
                       [token.replace("{state}", str(out / (name + "-state"))) for token in NATIVE[case["language"]]])
            with (out / (name + ".log")).open("wb") as log:
                c = Client(command, root, log)
                try:
                    with budget(c, row):
                        audit(c, case, name, points, row, args.profile, args.side, args.mode)
                finally:
                    c.close()
            row["maxProcesses"] = c.sample.count
            print(json.dumps(row), file=results, flush=True)
