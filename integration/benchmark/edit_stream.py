"""Measure process-cold completions, distinct edits, and revisited edit locations."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import tempfile

from bench import Client, elapsed, now
from edit_results import samples
from large import initialize, NATIVE
from project_edits import HERE, PROJECTS, Workspace, check_items, complete, stage, units

# Each row extracts a local variable at an existing use site. Type a member
# one character at a time, preserving the rest of the source and arguments.
# Site, expression, method, expected source and four different local names.
SITES = {
    "javascript": [
        (282, "this._children", "getFromCache", "getFromCache", ("children", "groups", "descendants", "entries")),
        (63, "a.module", "identifier", "identifier", ("origin", "leftModule", "sourceModule", "owner")),
        (298, "this._children", "has", "has", ("children", "groups", "descendants", "entries")),
    ],
    "typescript": [
        (126, "page.promiseIndexes", method, "delete", ("pending", "requests", "indexes", "waiting"))
        for method in ("delete", "add", "has")
    ] + [
        (129, "page.cts", method, "cancel", ("source", "tokenSource", "requestSource", "cancellation"))
        for method in ("cancel", "dispose")
    ],
}


def edits(lang, original):
    lines = original.split("\n")
    for variant in range(4):
        for line, receiver, method, old, names in SITES[lang]:
            current = lines[line - 1]
            needle = receiver + "." + old
            if current.count(needle) != 1:
                raise ValueError(f"unexpected source at {line}")
            indent = current[:len(current) - len(current.lstrip())]
            alias = names[variant]
            head, tail = current.split(needle)
            # Keep the truthiness check on the same value (a.module).
            head = head.replace(receiver + " ?", alias + " ?")
            definition = f"{indent}const {alias} = {receiver};"
            for n in range(1, len(method) + 1):
                prefix = head + alias + "." + method[:n]
                source = "\n".join([*lines[:line-1], definition, prefix + tail, *lines[line:]])
                yield method, n, source, {"line": line, "character": units(prefix)}


def stream(w, spec, row):
    # Wait for the first semantic result, outside the timed sequence.
    case = spec["completion"][0] if w.lang == "javascript" else spec["completion"][2]
    warm = complete(w, case, 0, row)
    if not warm["hit"]:
        raise ValueError("warmup failed")
    path = case["file"]
    original = w.read(path)
    for target, length, source, point in edits(w.lang, original):
        start = now()
        ref = w.change(path, source)
        result, _ = w.ask("completion", {**ref, "position": point, "context": {"triggerKind": 1}})
        ms = elapsed(start)
        check, _ = check_items(result, {"want": target})
        # Compare the entire reply including order, kinds and replacement edits.
        raw = json.dumps(result, sort_keys=True, ensure_ascii=False).encode()
        row["steps"].append(dict(target=target, length=length, ms=ms, **check,
                                 reply=hashlib.sha256(raw).hexdigest(),
                                 source=hashlib.sha256(source.encode()).hexdigest()))
    if len(row["steps"]) != 100 or len({step["source"] for step in row["steps"]}) != 100:
        raise ValueError("expected exactly 100 unique document versions")
    w.change(path, original)


def revisit(w, spec, row, cycles):
    """Replay the original three paging.ts changes in order, including restores."""
    probes = spec["completion"][:3]
    if [case["want"] for case in probes] != ["promiseIndexes", "CancellationTokenSource", "cancel"]:
        raise ValueError("the paging.ts probe order changed")
    for cycle in range(1, cycles + 1):
        for case in probes:
            result = complete(w, case, 5, row)
            row["completion"].append(dict(cycle=cycle, **result))


def run(args, lang, spec, side, case):
    native = side == "native"
    row = dict(language=lang, side=side, revision=PROJECTS[lang]["revision"], completion=[], steps=[])
    with tempfile.TemporaryDirectory(dir=args.out) as tmp, tempfile.TemporaryFile() as log:
        root = Path(tmp).resolve() / "project"
        stage(lang, args.sources / lang, root, native)
        os.environ["ONE_LSP_CACHE"] = str(root.parent / "runtime")
        os.environ["ONE_LSP_INDEX_CACHE"] = str(root.parent / "index")
        os.environ["XDG_CACHE_HOME"] = str(root.parent / "xdg")
        command = NATIVE[lang] if native else [str(getattr(args, side).resolve()), "--stdio"]
        c = Client(command, root, log, monitor=not args.no_sampling)
        try:
            initialize(c, lang, "native" if native else "one", "onDemand", editing=True, disable_cache=True)
            w = Workspace(c, lang)
            if args.revisit:
                revisit(w, spec, row, args.revisit)
            elif case:
                row["completion"].append(complete(w, case, 0, row))
            else:
                stream(w, spec, row)
            row["sources"] = w.digests
        finally:
            c.close()
        if c.sample is not None:
            row.update(peakMiB=round(c.sample.peak / 2**20, 2), maxProcesses=c.sample.count)
    return row


def signature(row):
    if row["steps"]:
        return [(s["source"], s["reply"]) for s in row["steps"]]
    return [(c["name"], c["hit"], c["rank"], c["count"]) for c in row["completion"]]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--one", type=Path, required=True)
    parser.add_argument("--baseline", type=Path)
    parser.add_argument("--native", action="store_true")
    parser.add_argument("--no-sampling", action="store_true",
                        help="omit process-tree polling and memory measurements for latency-only runs")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--revisit", type=int, metavar="CYCLES",
                      help="cycle between three TypeScript completion locations in one session")
    mode.add_argument("--cold", action="store_true", help="restart before every existing probe instead of typing")
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    if args.revisit is not None and args.revisit < 1:
        parser.error("--revisit must be positive")
    args.out.mkdir(parents=True, exist_ok=True)
    ok = True
    sides = (["baseline"] if args.baseline else []) + ["one"] + (["native"] if args.native else [])
    with (args.out / "edits.jsonl").open("x") as file:
        for i, lang in enumerate(["typescript"] if args.revisit else SITES):
            spec = json.loads((HERE / "edit_cases" / (lang + ".json")).read_text())
            for j, case in enumerate(spec["completion"] if args.cold else [None]):
                results = {}
                for side in (sides if (i + j) % 2 == 0 else reversed(sides)):
                    r = results[side] = run(args, lang, spec, side, case)
                    print(json.dumps(r), file=file, flush=True)
                    observations = r["completion"] or r["steps"]
                    ok &= all(x["hit"] and x.get("stable", True) for x in observations)
                    ok &= args.no_sampling or side == "native" or r["maxProcesses"] == 1
                    if args.revisit:
                        # Include first use. Only the request following each
                        # mutation counts, never its five unchanged repeats.
                        timing = samples(x["readyMs"] for x in observations[2::3] if x["hit"])
                    elif case:
                        timing = r.get("firstHitMs")
                    else:
                        timing = samples(x["ms"] for x in observations)
                    print(lang, side, sum(x["hit"] for x in observations), timing, flush=True)
                ok &= all(r["sources"] == results["one"]["sources"] for r in results.values())
                if "baseline" in results:
                    ok &= signature(results["one"]) == signature(results["baseline"])
    if not ok:
        raise SystemExit("missing candidate, divergent replies or unexpected process count")


if __name__ == "__main__":
    main()
