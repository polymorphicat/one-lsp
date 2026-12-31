"""Exercise editor operations through LSP on private copies of real source trees."""
import argparse
import collections
import hashlib
import json
import os
import re
import shutil
import tempfile
import time
from pathlib import Path

from bench import Client, elapsed, now
from edit_results import strict_one
from fixtures import CASES, dotty_project, restore_sdk
from prepare_edits import PROJECTS
from large import NATIVE, initialize, opened, changed

HERE = Path(__file__).resolve().parent
FORMATTERS = {"python": ("ruff", ["ruff", "server"]), "scala": ("metals", ["metals"])}


def lines(text):
    return text.split("\n")


def units(text):
    return len(text.encode("utf-16-le")) // 2


def apply(text, edits):
    """Reject stale, out-of-bounds, split-surrogate and overlapping ranges."""
    chunks = lines(text)
    starts = [0]
    for line in chunks:
        starts.append(starts[-1] + len(line) + 1)

    def offset(pos):
        row, col = pos["line"], pos["character"]
        # bash-language-server uses LSP's maximum unsigned position
        # as an explicit end-of-document marker in whole-file edits.
        if (row, col) == (2**31 - 1, 2**31 - 1):
            return len(text)
        if row == len(chunks) and col == 0:
            return len(text)
        if not 0 <= row < len(chunks) or col < 0:
            raise ValueError("invalid position")
        data = chunks[row].encode("utf-16-le")
        if col * 2 > len(data):
            raise ValueError("invalid character")
        return starts[row] + len(data[:col*2].decode("utf-16-le"))

    spans = sorted((offset(e["range"]["start"]), offset(e["range"]["end"]), e["newText"])
                   for e in edits or [])
    result = []
    last = 0
    for start, end, replacement in spans:
        if not last <= start <= end:
            raise ValueError("overlapping formatting edits")
        result.extend([text[last:start], replacement])
        last = end
    result.append(text[last:])
    return "".join(result)


def mutation(text, test, cursor=False):
    data = lines(text)
    old, new, index = test["from"], test["to"], test["line"] - 1
    if not old or index < 0 or index >= len(data) or data[index].count(old) != 1:
        raise ValueError("wrong source line: " + str(test))
    if old == new or "\n" in new or new.count("§") != int(cursor):
        raise ValueError("invalid mutation: " + test["name"])
    if not cursor and re.sub(r"[ \t]", "", old) != re.sub(r"[ \t]", "", new):
        raise ValueError("format mutation changed tokens")
    col = data[index].index(old)
    data[index] = data[index].replace(old, new.replace("§", ""))
    return "\n".join(data), {"line": index, "character": units(data[index][:col] + new.split("§")[0])}


def compact(text):
    return re.sub(r"\s+", "", text)


def stage(lang, source, root, native):
    # Avoid executing upstream builds. Use the same C# source set on both sides.
    if lang == "csharp":
        for src in source.rglob("*.cs"):
            if src.is_symlink():
                raise ValueError("unexpected C# symlink")
            dest = root / src.relative_to(source)
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(src, dest)
        if native:
            (root / "demo.csproj").write_text(CASES[lang].extra["demo.csproj"])
            restore_sdk(root)
        return
    shutil.copytree(source, root, symlinks=True,
                    ignore=shutil.ignore_patterns(".git", "node_modules", ".gradle", "target", "__pycache__"))
    if not native:
        return
    if lang == "java":
        for name, data in CASES[lang].extra.items():
            paths = ("gson/src/main/java", "gson/src/test/java")
            entries = "".join(f'<classpathentry kind="src" path="{d}"/>' for d in paths)
            (root / name).write_text(data.replace('<classpathentry kind="src" path="src"/>', entries))
    if lang == "scala":
        dotty_project(root, root / "shared/src/main/scala")
    if lang == "kotlin":
        # Only the classpath provider may run. Do not discover Gradle wrappers.
        for pattern in ("*.gradle*", "gradlew*", "pom.xml"):
            for path in root.glob(pattern):
                if path.is_file():
                    path.unlink()


def checked_source(root, relative):
    if Path(relative).is_absolute():
        raise ValueError("absolute source path")
    path = (root / relative).resolve()
    if not path.is_relative_to(root):
        raise ValueError("outside of checkout")
    return path.read_bytes()


class Workspace:
    def __init__(self, c, lang):
        self.c = c
        self.lang = lang
        self.versions = collections.Counter()
        self.originals = {}
        self.digests = {}

    def read(self, path):
        if path not in self.originals:
            data = checked_source(self.c.root, path)
            self.digests[path] = hashlib.sha256(data).hexdigest()
            # A BOM is an encoding marker on disk, not a document character.
            self.originals[path] = data.decode("utf-8-sig")
        return self.originals[path]

    def change(self, path, text):
        ref = {"textDocument": {"uri": (self.c.root / path).as_uri()}}
        if not self.versions[path]:
            opened(self.c, ref, self.lang, self.read(path))
            self.versions[path] = 1
        self.versions[path] += 1
        changed(self.c, ref, self.versions[path], text)
        return ref

    def ask(self, method, params):
        start = now()
        value = self.c.ask("textDocument/" + method, params, 60)
        ms = elapsed(start)
        if self.c.last_error:
            raise ValueError("LSP error " + str(self.c.last_error)[:250])
        return value, ms


def names(item):
    # JDT, clangd and OmniSharp can include annotations or signatures.
    for key in ("label", "filterText", "insertText"):
        value = item.get(key, "").strip()
        if value:
            # Keep the intermediate calls in Go deep completions: a
            # suggestion for Unwrap().Header is distinct from Unwrap().
            yield re.split(r"[\s:<\[]|\((?!\)\.)", value, 1)[0]


def check_items(reply, test):
    items = reply.get("items", []) if isinstance(reply, dict) else reply or []
    # This is the raw LSP rank. Clients may additionally fuzzy-filter or
    # apply their own preference model, which this editor-free test omits.
    ordered = sorted(items, key=lambda item: item.get("sortText") or item["label"])
    positions = {}
    for i, item in enumerate(ordered, 1):
        for name in names(item):
            positions.setdefault(name, i)
    required = [test["want"], *test.get("also", [])]
    missing = [name for name in required if name not in positions]
    wrong = [name for name in test.get("absent", []) if name in positions]
    result = dict(hit=not missing and not wrong, rank=positions.get(test["want"]),
                  count=len(items), missing=missing, wrong=wrong)
    return result, [item.get("label", "")[:70] for item in ordered[:8]]


def complete(workspace, test, repeat, row):
    path = test["file"]
    original = workspace.read(path)
    text, pos = mutation(original, test, True)
    c = workspace.c
    start = now()
    ref = workspace.change(path, text)
    params = {**ref, "position": pos, "context": {"triggerKind": 1}}
    reply, _ = workspace.ask("completion", params)
    first = elapsed(start)
    if "firstResponseMs" not in row:
        row["firstResponseMs"] = elapsed(c.start)
    check, labels = check_items(reply, test)
    first_hit = check["hit"]
    first_rank = check["rank"]
    attempts = 1
    # Native servers can finish indexing after an initial empty result.
    # The single-process server handles on-demand completion synchronously.
    # Do not score retries as a fast first response.
    until = c.start + (30 if workspace.lang in ("java", "rust", "csharp", "kotlin") else 10)
    while row["side"] == "native" and not check["hit"] and now() < until and attempts < 13:
        time.sleep(0.25 if attempts <= 4 else 1)
        reply, _ = workspace.ask("completion", params)
        check, labels = check_items(reply, test)
        attempts += 1
    ready = elapsed(start) if check["hit"] else None
    if not row["completion"] and check["hit"]:
        row["firstHitMs"] = elapsed(c.start)
    warm = []
    stable = True
    for _ in range(repeat):
        result, ms = workspace.ask("completion", params)
        warm.append(ms)
        later, _ = check_items(result, test)
        stable &= later["hit"] == check["hit"]
    workspace.change(path, original)
    print(" ", test["name"], test["want"], check, labels if not check["hit"] else "", flush=True)
    return dict(name=test["name"], firstHit=first_hit, firstRank=first_rank, changeMs=first,
                readyMs=ready, attempts=attempts,
                stable=stable, warmMs=warm, **check)


def type_prefix(workspace, case):
    """Send a new version for each prefix, preserving the expression and trailing arguments."""
    target, path = case["want"], case["file"]
    original = workspace.read(path)
    if case["from"].count(target) != 1:
        raise ValueError("typing probe needs one exact target")
    steps = []
    for length in range(1, len(target) + 1):
        to = case["from"].replace(target, target[:length] + "§")
        text, pos = mutation(original, dict(case, to=to), True)
        start = now()
        ref = workspace.change(path, text)
        reply, _ = workspace.ask("completion", {**ref, "position": pos, "context": {"triggerKind": 1}})
        ms = elapsed(start)
        result, _ = check_items(reply, case)
        steps.append({"length": length, "ms": ms, **result})
    workspace.change(path, original)
    return {"name": case["name"], "target": target, "steps": steps}


def gaps(text):
    """Measure indentation independently of CRLF versus LF. File equality stays exact."""
    result = {}
    skipped = 0
    for run in re.finditer(r"\s+", text):
        result[run.start() - skipped] = run.group().replace("\r\n", "\n")
        skipped += len(run.group())
    return result


def changed_gaps(original, dirty, clean, fixed):
    # Line numbers alone are insufficient after a formatter wraps a long
    # expression. Only align when all non-whitespace characters match.
    if not compact(original) == compact(clean) == compact(fixed):
        return None
    before, after = gaps(original), gaps(dirty)
    expected, actual = gaps(clean), gaps(fixed)
    return {i: expected.get(i) == actual.get(i) and actual.get(i) != after.get(i)
            for i in before.keys() | after.keys() if before.get(i) != after.get(i)}


def format_file(workspace, spec, path, tests, repeat):
    original = workspace.read(path)
    dirty = original
    for test in tests:
        dirty, _ = mutation(dirty, test)
    options = {key: spec[key] for key in ("insertSpaces", "tabSize")}

    def format_once(text):
        start = now()
        ref = workspace.change(path, text)
        edits, _ = workspace.ask("formatting", {**ref, "options": options})
        ms = elapsed(start)
        return apply(text, edits), ms

    fixed, first = format_once(dirty)
    clean, _ = format_once(original)
    twice, _ = format_once(fixed)
    times = []
    stable = True
    for _ in range(repeat):
        result, ms = format_once(dirty)
        times.append(ms)
        stable &= fixed == result
    workspace.change(path, original)
    # A formatter should not introduce an encoding marker into the text.
    summary = dict(file=path, firstMs=first, warmMs=times, stable=stable, idempotent=twice == fixed,
                   converged=fixed == clean, changed=dirty != fixed, sameTokens=compact(fixed) == compact(original),
                   bomChanged=fixed.startswith("\ufeff") != original.startswith("\ufeff"),
                   cleanChanged=clean != original, cleanLinesChanged=sum(a != b for a,b in
                       zip(lines(clean),lines(original))) if len(lines(clean)) == len(lines(original)) else None,
                   edits=[])
    offsets = changed_gaps(original, dirty, clean, fixed)
    for test in tests:
        line = test["line"] - 1
        before = lines(dirty)[line]
        expected = lines(original)[line]
        # A formatter can change line breaks. Require whole-file convergence
        # or compare an unambiguous preserved line with the clean formatting.
        hit = summary["converged"] and summary["changed"]
        if not hit and offsets is not None:
            start = len(compact("".join(lines(original)[:line])))
            end = start + len(compact(expected))
            matches = [ok for pos, ok in offsets.items() if start <= pos < end]
            hit = bool(matches) and all(matches)
        elif not hit and len(lines(fixed)) == len(lines(clean)) == len(lines(original)):
            actual, canonical = lines(fixed)[line], lines(clean)[line]
            hit = compact(actual) == compact(expected) and actual == canonical and actual != before
        summary["edits"].append(dict(name=test["name"], hit=hit))
        if not hit:
            print(" ", test["name"], "miss", repr(before[:130]), "=>", repr(lines(fixed)[line][:130])
                  if line < len(lines(fixed)) else "<moved>", flush=True)
    print(" ", path, "converged", fixed == clean, "idempotent", twice == fixed, flush=True)
    return summary


def stress(workspace, spec, rounds):
    """Alternate completion and formatting and compare identical restored revisions."""
    completion = spec["completion"][0]
    target = completion["file"]
    source, pos = mutation(workspace.read(target), completion, True)
    case = spec["format"][0]
    path = case["file"]
    original = workspace.read(path)
    dirty, _ = mutation(original, case)
    options = {key: spec[key] for key in ("insertSpaces", "tabSize")}

    def formatted(text):
        ref = workspace.change(path, text)
        edits, _ = workspace.ask("formatting", {**ref, "options": options})
        return apply(text, edits)

    fixed = formatted(original)
    samples = []
    for i in range(1, rounds + 1):
        ref = workspace.change(target, source + "\n" * (1 + i % 3))
        result, _ = workspace.ask("completion", {**ref, "position": pos, "context": {"triggerKind": 1}})
        if not check_items(result, completion)[0]["hit"]:
            raise ValueError(f"lost completion at edit {i}")
        workspace.change(target, workspace.read(target))
        if formatted(dirty) != fixed:
            raise ValueError(f"formatting drift at edit {i}")
        workspace.change(path, original)
        if i == 1 or i % 4 == 0:
            state = workspace.c.ask("oneLsp/status", {"includeMemory": True})
            mem = state["processMemory"]
            samples.append(dict(iteration=i, files=state["loaded"],
                                index=state["indexMemory"][workspace.lang]["estimatedBytes"],
                                rss=mem["rssBytes"], live=mem["goLastGCLiveBytes"],
                                rust=mem["rustHeapBytes"], cycles=mem["gcCycles"]))
    return samples


def validate_cases(lang, spec):
    if lang not in PROJECTS or not 1 <= spec["tabSize"] <= 16 or type(spec["insertSpaces"]) is not bool:
        raise ValueError("invalid language or format settings")
    for kind in ("completion", "format"):
        probes = spec[kind]
        if len(probes) < 3 or len({t["name"] for t in probes}) != len(probes):
            raise ValueError(f"{lang} needs at least three distinct {kind} probes")
        if kind == "format" and len({(t["file"], t["line"]) for t in probes}) != len(probes):
            raise ValueError("use one format mutation per line")
        for test in probes:
            if kind == "completion" and (set([test["want"], *test.get("also", [])]) & set(test.get("absent", []))):
                raise ValueError("conflicting completion expectations")


def run(args, lang, spec, trial, side, stream):
    auxiliary = lang in FORMATTERS and FORMATTERS[lang][0] == side
    native = side == "native" or auxiliary
    label = f"{lang}-{side}-{trial}"
    print(label, flush=True)
    row = dict(language=lang, revision=PROJECTS[lang]["revision"], side=side,
               trial=trial, completion=[], format=[])
    with tempfile.TemporaryDirectory(dir=args.out) as tmp, (args.out / (label + ".log")).open("wb") as log:
        temp = Path(tmp).resolve()
        root = temp / "project"
        if side == "metals":
            # Standalone formatting has no need for a build import or BSP.
            shutil.copytree(args.sources / lang / "shared", root / "shared")
            (root / ".scalafmt.conf").write_text('version = "3.9.10"\nrunner.dialect = scala213\n')
        else:
            stage(lang, args.sources / lang, root, native)
        os.environ["ONE_LSP_INDEX_CACHE"] = str(temp / "index")
        os.environ["ONE_LSP_CACHE"] = str(temp / "one")
        os.environ["XDG_CACHE_HOME"] = str(temp / "xdg")
        command = [part.replace("{root}", str(root)).replace("{state}", str(temp / "state"))
                   .replace("{dotty}", os.environ.get("ONE_LSP_BENCH_DOTTY", "")) for part in NATIVE[lang]] if native else [
                       str((args.baseline if side == "baseline" else args.one).resolve()), "--stdio"]
        if auxiliary:
            command = FORMATTERS[lang][1]
        c = Client(command, root, log)
        try:
            info = initialize(c, lang, "native" if native else "one", "onDemand", editing=True)
            row["initMs"] = elapsed(c.start)
            # Store only the release number, never the process ID or local paths.
            if not native:
                row["serverVersion"] = info["serverInfo"]["version"]
            caps = info["capabilities"]
            w = Workspace(c, lang)
            for path in spec.get("open", []) if not auxiliary else []:
                w.change(path, w.read(path))
            for test in spec["completion"] if not auxiliary else []:
                row["completion"].append(complete(w, test, args.repeat, row))
            row["formatOffered"] = caps.get("documentFormattingProvider") not in (None, False)
            if row["formatOffered"]:
                files = collections.defaultdict(list)
                for case in spec["format"]:
                    files[case["file"]].append(case)
                for path, tests in files.items():
                    row["format"].append(format_file(w, spec, path, tests, args.repeat))
            else:
                print("  formatting unavailable", flush=True)
            if not auxiliary:
                row["typing"] = [type_prefix(w, case) for case in spec["completion"] if case.get("typing")]
            if args.cycles:
                row["samples"] = stress(w, spec, args.cycles)
                if len({(s["files"], s["index"]) for s in row["samples"]}) != 1:
                    raise ValueError("retained index size or file count changed for identical revisions")
            if not native:
                state = c.ask("oneLsp/status", {"includeMemory": True})
                row["index"] = {k:state[k] for k in ("discovered", "loaded", "failed")}
            for path, digest in w.digests.items():
                if hashlib.sha256(checked_source(root, path)).hexdigest() != digest:
                    raise ValueError("service changed file on disk")
            row["sources"] = w.digests
        except Exception as exc:
            print(label, type(exc).__name__, str(exc)[:350], flush=True)
            row["failure"] = type(exc).__name__
        finally:
            c.close()
        row.update(peakMiB=round(c.sample.peak / 2**20, 2), maxProcesses=c.sample.count,
                   cpuMs=round(sum(c.sample.cpu.values()) * 1000))
    print(label, row["peakMiB"], "MiB", row.get("firstResponseMs"), "ms", flush=True)
    print(json.dumps(row, ensure_ascii=False), file=stream, flush=True)
    if args.check_one and side == "one" and not strict_one(row, spec):
        print(label, "failed editing regression check", flush=True)
        return False
    return not row.get("failure")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("languages", nargs="+")
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--cases", type=Path, default=HERE / "edit_cases")
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--one", type=Path, required=True)
    parser.add_argument("--baseline", type=Path)
    parser.add_argument("--sides", nargs="+", choices=["one", "baseline", "native"], default=["one", "native"])
    parser.add_argument("--supplement", action="store_true",
                        help="use additional, separately measured Python/Scala formatting LSPs")
    parser.add_argument("--cycles", type=int, default=0,
                        help="separate One-only stress run, use a multiple of four")
    parser.add_argument("--check-one", action="store_true", help="fail on incomplete or unstable One LSP results")
    parser.add_argument("--repeat", type=int, default=5)
    parser.add_argument("--rounds", type=int, default=1)
    args = parser.parse_args()
    if min(args.repeat, args.rounds) < 1 or len(set(args.sides)) != len(args.sides):
        parser.error("provide unique sides and positive counts")
    if args.cycles and (args.cycles < 8 or args.cycles % 4 or args.sides != ["one"] or args.supplement):
        parser.error("stress runs need --sides one and a multiple of four cycles (at least eight)")
    if "baseline" in args.sides and not args.baseline:
        parser.error("--baseline is required for the baseline side")
    args.out.mkdir(exist_ok=True, parents=True)
    languages = list(NATIVE) if args.languages == ["all"] else args.languages
    ok = True
    with (args.out / "project-edits.jsonl").open("x") as stream:
        for trial in range(1, args.rounds + 1):
            for lang in languages:
                spec = json.loads((args.cases / (lang + ".json")).read_text())
                validate_cases(lang, spec)
                sides = list(args.sides)
                if args.supplement and lang in FORMATTERS:
                    sides.append(FORMATTERS[lang][0])
                for side in (sides if trial % 2 else reversed(sides)):
                    ok &= run(args, lang, spec, trial, side, stream)
    if not ok:
        raise SystemExit("incomplete evaluation")


if __name__ == "__main__":
    main()
