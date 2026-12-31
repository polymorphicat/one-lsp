"""Check every UTF-16 span of pinned Kubernetes Go references, without an editor."""
import argparse
import json
import os
import statistics
import time
from pathlib import Path

from bench import elapsed, now
from large import CASES, budget, changed, inputs, opened
from large_session import query, require
from single_memory import daemon, fingerprint, locations, native

CASE = CASES["go"]
FIXTURE = json.loads(Path(__file__).with_name("go_reference_cases.json").read_text())


def check(client, point, expected, label, row):
    start = now()
    result = client.ask("textDocument/references", {**point, "context": {"includeDeclaration": False}}, 240)
    ms = elapsed(start)
    refs = locations(client.root, result)
    actual = fingerprint(refs)
    require(all(expected[k] == v for k, v in actual.items()), f"{label}: unexpected references {actual}")
    row["queries"][label] = {"ms": ms, "count": len(refs)}
    return refs


def memory(client, changes):
    status = client.ask("oneLsp/status", {"includeMemory": True}, 30)
    proc = status["processMemory"]
    return dict(changes=changes, rssBytes=proc["rssBytes"], goLiveBytes=proc["goLastGCLiveBytes"],
                gcCycles=proc["gcCycles"], **status["goCheckMemory"])


def check_edits(client, raw, use, decl, refs, pairs, row):
    require(raw.count(CASE["original"]) == 1, "ambiguous edit fixture")
    edited = raw.replace(CASE["original"], "IsValidPortName(port.Port.StrVal)", 1)
    after = [r for r in refs if r[:2] != [CASE["caller"], CASE["callLine"]]]
    require(len(after) == len(refs) - 1, "unexpected edit fixture")
    removed, original = fingerprint(after), fingerprint(refs)
    samples = [memory(client, 0)]
    durations = []
    for i in range(1, pairs + 1):
        changed(client, use, 2 * i, edited)
        check(client, decl, removed, "edit", row)
        changed(client, use, 2 * i + 1, raw)
        check(client, use, original, "undo", row)
        durations.extend(row["queries"][label]["ms"] for label in ("edit", "undo"))
        if i % max(1, pairs // 10) == 0 or i == pairs:
            samples.append(memory(client, i * 2))
    require(len({(s["packages"], s["estimatedBytes"]) for s in samples}) == 1, "checked cache changed")
    row["edits"] = dict(changes=2 * pairs, medianMs=statistics.median(durations), maxMs=max(durations),
                        samples=samples)


def run(args, work, trial):
    root = args.root.resolve()
    raw, _, source, use, decl = inputs(root, CASE)
    row = dict(trial=trial, entry=args.entry, queries={})
    with (work / f"{trial}.log").open("xb") as log:
        manager = daemon(args.one.resolve(), root, "go", work, log) if args.one else native(root, "go", work, log)
        with manager as (client, server), budget(server, row):
            if args.entry == "declaration":
                opened(client, decl, "go", source)
            else:
                opened(client, use, "go", raw)
            if args.entry == "jump":
                deadline = now() + 90
                while not query(client, use, decl):
                    require(args.gopls and now() < deadline, "definition missed")
                    time.sleep(.4)
                row["definitionMs"] = elapsed(server.start)
            first = FIXTURE["symbols"][CASE["symbol"]]
            point = use if args.entry == "caller" else decl
            refs = check(client, point, first, "first", row)
            if args.one:
                status = client.ask("oneLsp/status", {"includeMemory": True}, 30)
                row.update(loaded=status["loaded"], checked=status["goCheckMemory"]["packages"],
                           cache=status["cache"]["files"])
            check(client, decl, first, "repeat", row)
            check(client, use, first, "fromCaller", row)
            row["navigationPeakBytes"] = server.sample.peak
            if args.one and args.entry != "declaration":
                check_edits(client, raw, use, decl, refs, args.edit_pairs, row)
                row["edits"]["peakBytes"] = server.sample.peak
            for name, expected in FIXTURE["symbols"].items():
                if name == CASE["symbol"]:
                    continue
                path = root / expected["path"]
                line = expected["line"] - 1
                require(path.read_text().splitlines()[line].startswith(f"func {name}("), f"wrong revision: {name}")
                at = {"textDocument": {"uri": path.as_uri()}, "position": {"line": line, "character": 5}}
                check(client, at, expected, name, row)
            if args.one:
                require(server.sample.count == 1, "unexpected child process")
    return row


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--one", type=Path)
    mode.add_argument("--gopls", action="store_true")
    parser.add_argument("--root", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--entry", choices=["jump", "caller", "declaration"], default="jump")
    parser.add_argument("--rounds", type=int, default=2)
    parser.add_argument("--edit-pairs", type=int, default=1, help="edit/undo cycles per One LSP caller session")
    args = parser.parse_args()
    if args.edit_pairs < 1 or (args.edit_pairs != 1 and (args.gopls or args.entry == "declaration")):
        parser.error("edit pairs require One LSP and an open caller")
    if args.rounds < 1 or (args.gopls and args.entry != "jump"):
        parser.error("use positive rounds and the jump entry for gopls")
    require(CASE["revision"] == FIXTURE["revision"], "refresh the reference fixture for this revision")
    work = args.out.resolve()
    work.mkdir(parents=True, exist_ok=False)
    os.environ["XDG_CACHE_HOME"] = str(work / "xdg")
    with (work / "results.jsonl").open("x") as out:
        for trial in range(1, args.rounds + 1):
            result = run(args, work, trial)
            print(json.dumps(result), file=out, flush=True)
            print(trial, result["queries"]["first"], result["queries"]["repeat"], flush=True)
