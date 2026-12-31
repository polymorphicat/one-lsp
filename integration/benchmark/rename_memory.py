"""Exercise repeated, unapplied rename previews in both new index families."""
import argparse
from dataclasses import replace
import json
from pathlib import Path

from bench import CASES, open_case, run
from features import rename_result


def sample(client, lang, case, row, deadline):
    use, _, _ = open_case(client, lang, case, row, deadline, editing=True)
    paths = [client.root / case.caller, client.root / case.target]
    paths.extend(p for p in client.root.rglob("*" + paths[0].suffix) if p not in paths)
    sources = {path.as_uri(): path.read_text() for path in paths}
    samples = []
    for i in range(1, 41):
        edit = client.ask("textDocument/rename", {**use, "newName": case.symbol + "d"}, deadline)
        if rename_result(edit, sources, case.symbol) != "hit":
            raise ValueError("incomplete or stale rename")
        if i == 1 or i % 5 == 0:
            status = client.ask("oneLsp/status", {"includeMemory": True})
            if status["loaded"] != len(sources):
                raise ValueError("unexpected index size")
            mem = status["processMemory"]
            samples.append(dict(preview=i, rss=mem.get("rssBytes"), live=mem["goLastGCLiveBytes"],
                                cycles=mem["gcCycles"], index=status["indexMemory"][lang]["estimatedBytes"]))
    if any(p.read_text() != sources[p.as_uri()] for p in paths):
        raise ValueError("preview modified disk")
    row["files"] = len(sources)
    row["samples"] = samples


def many_callers(lang, copies=256):
    case = CASES[lang]
    path = Path(case.caller)
    extra = dict(case.extra)
    for n in range(copies):
        other = path.with_name(f"Use{n}{path.suffix}")
        extra[str(other)] = case.code.replace("result", f"result{n}")
    return replace(case, extra=extra)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--one", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    args.out.mkdir(parents=True, exist_ok=True)
    with (args.out / "rename-memory.jsonl").open("x") as output:
        for lang in ("typescript", "kotlin"):
            result = run(lang, "one", [str(args.one.resolve())], 1, args.out, 30, sample, case=many_callers(lang))
            if "failure" in result:
                raise RuntimeError(result["failure"])
            print(json.dumps({k: result[k] for k in ("language", "files", "samples", "maxProcesses")}),
                  file=output, flush=True)
