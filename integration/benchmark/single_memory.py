"""Compare a fresh one-client daemon with a single native server tree, serially."""
import argparse
import contextlib
import hashlib
import json
import os
import statistics
import subprocess
import threading
import time
from pathlib import Path
from types import SimpleNamespace
from urllib.parse import unquote, urlsplit

from bench import Client, Sample, elapsed, matches, now
from large import (CASES as LARGE, NATIVE, budget, changed, declaration, flags_for,
                   initialize, inputs, open_body, opened)
from large_native_sessions import measure
from large_session import Session, query, require


CASES = {**LARGE, **json.loads(Path(__file__).with_name("additional_cases.json").read_text())}


@contextlib.contextmanager
def daemon(binary, root, lang, work, log, flags=None):
    home = work / "home"
    home.mkdir(mode=0o700, exist_ok=True)
    endpoint = home / ".local/share/one-lsp/run/workspace.sock"
    if len(os.fsencode(endpoint)) >= 104:
        raise ValueError("choose a shorter output directory")
    env = {**os.environ, "HOME": str(home), "ONE_LSP_INDEX_CACHE": str(work / "cache")}
    start = now()
    proc = subprocess.Popen([binary, "service", "run"], cwd=home, env=env,
                            stderr=log, start_new_session=True)
    sample = Sample(proc)
    thread = threading.Thread(target=sample.run, daemon=True)
    thread.start()
    try:
        while not endpoint.exists() and now() - start < 10 and proc.poll() is None:
            time.sleep(0.02)
        with contextlib.closing(Session(endpoint, root, lang, flags=flags)) as client:
            require(client.pid == proc.pid, "wrong daemon")
            yield client, SimpleNamespace(proc=proc, sample=sample, start=start)
    finally:
        sample.stop.set()
        thread.join()
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


@contextlib.contextmanager
def native(root, lang, work, log, flags=None):
    command = [part.replace("{state}", str(work / "state")).replace("{root}", str(root))
               .replace("{dotty}", os.environ.get("ONE_LSP_BENCH_DOTTY", "")) for part in NATIVE[lang]]
    with contextlib.closing(Client(command, root, log)) as client:
        initialize(client, lang, "native", "native", flags=flags)
        yield client, client


def locations(root, response):
    def span(item):
        path = Path(unquote(urlsplit(item["uri"]).path)).relative_to(root)
        r = item["range"]
        return [path.as_posix(), r["start"]["line"] + 1, r["start"]["character"] + 1,
                r["end"]["line"] + 1, r["end"]["character"] + 1]
    return sorted(span(item) for item in response)


def fingerprint(refs):
    return dict(count=len(refs), sha256=hashlib.sha256(json.dumps(refs).encode()).hexdigest())


def reference_query(client, point):
    start = now()
    refs = client.ask("textDocument/references", {**point, "context": {"includeDeclaration": False}}, 240)
    return refs or [], elapsed(start)


def check_inactive(row, refs):
    for point in row.get("inactiveReferences", []):
        point["checks"] += 1
        point["hits"] += sum(ref[:3] == point["at"] for ref in refs)
        require(not point["hits"], f"inactive reference at {point['at']}")


def verify_references(client, row, refs, use, decl, expected, case=None):
    """Use relative UTF-16 spans, retaining duplicates and ignoring response order."""
    first = locations(client.root, refs)
    row["spans"] = fingerprint(first)
    repeated, row["repeatMs"] = reference_query(client, decl)
    require(matches(repeated, use), "missing caller after idle")
    again = locations(client.root, repeated)
    row["repeatSpans"] = fingerprint(again)
    if case and "configuredReferences" in case:
        inactive = case["inactive"]["configured"]
        row["referenceSites"] = expected["count"]
        row["inactiveReferences"] = [dict(at=at, checks=0, hits=0) for at in inactive]
        expected = {"revision": expected["revision"], **case["configuredReferences"]}
        require(len(inactive) + expected["count"] == row["referenceSites"], "incomplete configured sites")
        check_inactive(row, first)
        check_inactive(row, again)
    if row["side"] == "one":
        require(row["revision"] == expected["revision"], "unexpected project revision")
        require({**row["spans"], "revision": row["revision"]} == expected, "changed baseline spans")
        require(row["spans"] == row["repeatSpans"], "changed spans after idle")
    if row["side"] == "one" or case and "declaration" in case:
        from_use, row["fromUseMs"] = reference_query(client, use)
        from_use = locations(client.root, from_use)
        check_inactive(row, from_use)
        row["fromUseSpans"] = fingerprint(from_use)
        if row["side"] == "one":
            require(from_use == first, "different spans from caller")


def navigate(client, server, row, data, wait, expected=None, case=None):
    original, _, source, use, target = data
    split = case is not None and "declaration" in case
    decl = target
    if split:
        open_body(client, case, data)
        row["openedBody"] = True
        source, decl = declaration(client.root, case, data)
    lang = row["language"]
    separate = use["textDocument"] != decl["textDocument"]
    preopen = row.get("openPair", False) and separate
    if preopen:
        opened(client, decl, lang, source)
    opened(client, use, lang, original)
    deadline = now() + 90
    while not query(client, use, target, decl if split else None):
        require(not split and row["side"] == "native" and now() < deadline, "navigation missed")
        time.sleep(0.4)
    row["definitionMs"] = elapsed(server.start)
    row["definitionPeakBytes"] = server.sample.peak
    if expected and row["side"] == "one":
        status = client.ask("oneLsp/status", {}, 60)
        row["jumpLoaded"] = status["loaded"]
        row["discovered"] = status["discovered"]
    # As in the multi-client run, only TS needs its declaration opened among
    # the original three projects. Use open declarations for the extra cases.
    row["openedDeclaration"] = preopen or (lang not in ("go", "java") and separate)
    if row["openedDeclaration"] and not preopen:
        opened(client, decl, lang, source)
    refs, row["referencesMs"] = reference_query(client, decl)
    row["references"] = len(refs)
    require(matches(refs, use), "missing caller")
    roots = [(row["side"], server.sample.process)]
    row["replyBytes"] = measure(roots)["rssBytes"]
    # Continue answering server requests, keeping the same buffers open.
    deadline = now() + wait
    while now() < deadline:
        try:
            client.next(deadline)
        except TimeoutError:
            break
    end = measure(roots)
    require(server.proc.poll() is None and end["rssBytes"] > 0, "server exited")
    row["idleBytes"] = end["rssBytes"]
    row["peakBytes"] = max(server.sample.peak, row["replyBytes"], row["idleBytes"])
    row["maxProcesses"] = max(server.sample.count, end["processes"])
    if row["side"] == "one":
        require(row["maxProcesses"] == 1, "unexpected child")
        status = client.ask("oneLsp/status", {"includeMemory": True}, 60)
        row["processMemory"] = status["processMemory"]
        row["loaded"] = status["loaded"]
        row["cache"] = status["cache"].get("files")
    if expected:
        verify_references(client, row, refs, use, decl, expected, case)


def verify_edits(client, row, case, data, pairs):
    """Remove one call in the overlay and restore it. Never touch the checkout."""
    raw, _, _, use, _ = data
    _, decl = declaration(client.root, case, data)
    lines = raw.splitlines(keepends=True)
    line = use["position"]["line"]
    original = case["original"]
    altered = original.replace(case["symbol"], case["symbol"] + "Missing", 1)
    lines[line] = lines[line].replace(original, altered, 1)
    edited = "".join(lines)
    expected = locations(client.root, reference_query(client, decl)[0])
    check_inactive(row, expected)
    remaining = [r for r in expected if r[:2] != [case["caller"], line + 1]]
    require(len(remaining) + 1 == len(expected), "ambiguous edit fixture")
    samples, durations = [], []
    for i in range(1, 2 * pairs + 1):
        changed(client, use, i + 1, edited if i % 2 else raw)
        refs, ms = reference_query(client, decl)
        actual = locations(client.root, refs)
        check_inactive(row, actual)
        require(actual == (remaining if i % 2 else expected), "stale overlay spans")
        durations.append(ms)
        if i % 2 == 0:
            status = client.ask("oneLsp/status", {"includeMemory": True}, 60)
            mem = status["processMemory"]
            require(status["loaded"] == row["loaded"], "edit expanded index")
            samples.append(dict(changes=i, rssBytes=mem["rssBytes"], liveBytes=mem["goLastGCLiveBytes"],
                                gcCycles=mem["gcCycles"]))
    # Keep enough observations to distinguish warm-up from continued growth.
    step = max(1, pairs // 20)
    row["edits"] = dict(changes=2 * pairs, medianMs=statistics.median(durations),
                        maxMs=max(durations), peakBytes=max(s["rssBytes"] for s in samples),
                        samples=samples[:-1:step] + [samples[-1]])


def run(args, name, side, cache, expected=None):
    case = CASES["rs" if name == "sync" else name]
    lang = case["language"]
    root = (args.sources if side == "one" else args.native).resolve() / name
    data = inputs(root, case)
    flags = flags_for(case, "configured")
    work = args.out.resolve() / name / side
    work.mkdir(parents=True, exist_ok=True)
    os.environ["XDG_CACHE_HOME"] = str(work / "xdg")
    row = dict(project=name, revision=case["revision"], language=lang, side=side, cacheMode=cache,
               waitSeconds=args.wait, openPair=args.open_pair)
    with (work / (cache + ".log")).open("xb") as log:
        manager = (daemon(args.one.resolve(), root, lang, work, log, flags) if side == "one"
                   else native(root, lang, work, log, flags))
        with manager as (client, server), budget(server, row):
            navigate(client, server, row, data, args.wait, expected, case)
            if expected and side == "one" and cache == "reuse" and args.edit_pairs:
                verify_edits(client, row, case, data, args.edit_pairs)
                require(server.sample.count == 1, "unexpected child while editing")
    return row


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    for flag in ("sources", "native", "one", "out"):
        parser.add_argument("--" + flag, type=Path, required=True)
    parser.add_argument("--projects", nargs="+", choices=[*CASES, "sync"], default=["go", "java", "ts"])
    parser.add_argument("--wait", type=int, default=5)
    parser.add_argument("--check-references", action="store_true",
                        help="check pinned navigation spans and time repeated lookups")
    parser.add_argument("--open-pair", action="store_true",
                        help="open both buffers before the first lookup on both servers")
    parser.add_argument("--side", choices=["one", "native", "both"], default="both")
    parser.add_argument("--edit-pairs", type=int, default=0,
                        help="also check unsaved changes and undos on One LSP after the reuse measurements")
    args = parser.parse_args()
    if args.edit_pairs < 0 or args.edit_pairs and (not args.check_references or args.side == "native"):
        parser.error("--edit-pairs requires --check-references and One LSP")
    cases = {}
    if args.check_references:
        cases = json.loads(Path(__file__).with_name("navigation_cases.json").read_text())
        cases.update(json.loads(Path(__file__).with_name("additional_spans.json").read_text()))
        if not set(args.projects) <= cases.keys():
            parser.error("use sync instead of rs for pinned Tokio references")
    if args.wait < 1 or len(set(args.projects)) != len(args.projects):
        parser.error("positive wait and distinct projects required")
    args.out.mkdir(parents=True, exist_ok=False)
    with (args.out / "results.jsonl").open("x") as rows:
        for project in args.projects:
            for cache, sides in (("new", ("one", "native")), ("reuse", ("native", "one"))):
                for side in sides:
                    if args.side not in ("both", side):
                        continue
                    print("start", project, cache, side, flush=True)
                    row = run(args, project, side, cache, cases.get(project))
                    print(json.dumps(row), file=rows, flush=True)
                    print("MiB", *[round(row[k + "Bytes"] / 2**20, 2) for k in ("peak", "idle")],
                          "refs", row["references"], flush=True)
