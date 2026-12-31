"""Stress typed navigation after real didChange notifications, one fresh service per language."""
import argparse
import importlib
import json
from functools import partial
from pathlib import Path

from bench import CASES, matches, open_case, point, run

# Distinguish targets in the per-language projects by a unique suffix.
# All use ASCII, so character and UTF-16 columns agree.
PROBES = {
    "go": ("First(", "First["),
    "rust": ("fee() -", "fee(&self) -> i32 { self.0"),
    "typescript": ("value.toFixed", "value: T"),
    "javascript": ("formatPrice(", "quote ="),
    "python": ("count\n\norder", "count: int"),
    "c": ("value)", "value; };\nstruct"),
    "cpp": ("pixels(inches)", "pixels(double"),
    "csharp": ("Quote(3)", "Quote(int count) => 2"),
    "java": ('render("x")', "render(String"),
    "kotlin": ("cardLabel()\nfun teamLabel", "cardLabel(): String"),
    "scala": ("labelUpper", "labelUpper: String"),
    "php": ("title(2)", "title(int"),
    "shellscript": ("target_dir", "target_dir="),
}


def stable_index(samples):
    # The edit cycles through three texts. Compare only equal revisions.
    seen = {}
    for sample in samples:
        variant = sample["iteration"] % 3
        size = sample["index"]
        if size <= 0 or seen.setdefault(variant, size) != size:
            return False
    return len(seen) == 3 and len({s["files"] for s in samples}) == 1


def stress(c, lang, case, row, deadline, rounds=24):
    use, decl, _ = open_case(c, lang, case, row, deadline, editing=True)
    symbol, definition = PROBES[lang]
    target = point(decl["textDocument"]["uri"], case.declaration, definition)
    samples = row["samples"] = []
    for i in range(1, rounds + 1):
        text = case.code + "\n" * (i % 3 + 1)
        c.send(method="textDocument/didChange", params={
            "textDocument": {**use["textDocument"], "version": i + 1},
            "contentChanges": [{"text": text}],
        })
        at = point(use["textDocument"]["uri"], text, symbol)
        if lang == "shellscript":
            at["position"]["character"] += 1
        result = c.ask("textDocument/definition", at, deadline)
        if not matches(result, target):
            raise ValueError(f"wrong target on iteration {i}: {result}")
        for method in ("textDocument/hover", "textDocument/diagnostic"):
            c.ask(method, at, deadline)
            if c.last_error:
                raise ValueError((method, c.last_error))
        if i == 1 or i % 4 == 0:
            status = c.ask("oneLsp/status", {"includeMemory": True})
            mem = status["processMemory"]
            samples.append(dict(iteration=i, rss=mem.get("rssBytes"), live=mem["goLastGCLiveBytes"],
                                cycles=mem["gcCycles"], files=status["loaded"],
                                index=status["indexMemory"][lang]["estimatedBytes"]))
    if not stable_index(samples):
        raise ValueError("file count or retained index size changed for an identical text")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--one", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--languages", nargs="+", choices=list(PROBES), default=list(PROBES))
    parser.add_argument("--rounds", type=int, default=24,
                        help="positive multiple of 12, at least 24 (default 24)")
    args = parser.parse_args()
    if args.rounds < 24 or args.rounds % 12:
        parser.error("--rounds must be a multiple of 12 and at least 24")
    args.out.mkdir(parents=True, exist_ok=True)
    failed = []
    with (args.out / "semantic-memory.jsonl").open("x") as stream:
        for lang in args.languages:
            case = importlib.import_module("cases." + lang).project(CASES[lang])
            row = run(lang, "one", [str(args.one.resolve())], 1, args.out, max(60, args.rounds),
                      partial(stress, rounds=args.rounds), case=case)
            keys = ("language", "maxProcesses", "peakMiB", "samples", "failure")
            print(json.dumps({k: row[k] for k in keys if k in row}), file=stream, flush=True)
            if "failure" in row or row["maxProcesses"] != 1:
                failed.append(lang)
            print(lang, row.get("failure", row["peakMiB"]), flush=True)
    if failed:
        raise SystemExit("failed: " + ", ".join(failed))
