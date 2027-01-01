"""Check that workspace search includes the actual declaration, even with overloads."""
import argparse
from hashlib import sha256
import json
from pathlib import Path

from workload import BENCH, PROJECTS, full_identifier, position, prepare, same_name
from accuracy.run import describe, validate
from probes import bounds, point, relative, save, session


def matches(root, query, symbols):
    """Return the number of exact occurrences. Extra overloads elsewhere are legal."""
    path, line, column = position(query["definition"])
    width = len(query["symbol"].encode("utf-16-le")) // 2
    expected = ((line, column), (line, column + width))
    hits = 0
    for symbol in symbols:
        loc = symbol["location"]
        if (same_name(symbol["name"], query["symbol"]) and relative(root, loc["uri"]) == path
                and bounds(loc["range"]) == expected):
            hits += 1
    return hits


def cases(sources, key):
    accuracy = BENCH / "accuracy"
    plan = prepare(sources, [key], accuracy / "plans", 20)
    queries = plan["queries"][key]
    # Use exactly the same cyclic order as Trace.request, without assuming
    # 100 requests are 100 distinct targets.
    runs = {"trace": [queries[i % len(queries)] for i in range(100)]}
    inputs = {"trace": plan["inputs"][key]}
    if key == "ts":
        root = sources / key
        for sample in ("plans", "second"):
            raw = (accuracy / sample / "ts.json").read_bytes()
            data = json.loads(raw)
            inputs[sample] = {"planSha256": sha256(raw).hexdigest(),
                              "sourceSha256": validate(root, key, data)}
            runs[sample] = [full_identifier(
                (root / q["path"]).read_text(encoding="utf-8").split("\n")[q["line"]], q)
                for q in data["queries"]]
    return plan["files"], runs, inputs


def replay(args, key):
    files, runs, inputs = cases(args.sources, key)
    root = args.sources / key
    report = {"inputs": inputs, "server": describe(key, args.one_lsp), "replies": {}}
    success = True
    for mode in ("onDemand", "preload"):
        replies = report["replies"][mode] = {}
        with session(root, key, args.out / "logs" / mode, args.one_lsp, mode=mode) as client:
            for _, path in files:
                client.open(point(root, {"path": path, "line": 0, "character": 0}))
            for sample, queries in runs.items():
                rows = replies[sample] = []
                for q in queries:
                    answer = client.ask("workspace/symbol", {"query": q["symbol"]}, 180)
                    if client.last_error or not isinstance(answer, list):
                        raise ValueError(f"{key} {mode} workspace/symbol failed")
                    rows.append({"name": q["symbol"], "target": q["definition"],
                                 "matches": matches(root, q, answer), "results": len(answer)})
                hits = sum(row["matches"] == 1 for row in rows)
                print(f"{key} {mode} {sample} {hits}/{len(rows)} exact declarations", flush=True)
                success &= hits == len(rows)
            missing = client.ask("workspace/symbol", {"query": "__oneLspAbsentMember97F3__"}, 180)
            if client.last_error or missing != []:
                raise ValueError(f"{key} {mode} expected no result for an absent symbol")
    save(args.out / f"{key}.json", report)
    return success


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--one-lsp", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--projects", nargs="+", choices=PROJECTS, default=["ts"])
    args = parser.parse_args()
    args.sources = args.sources.resolve()
    results = [replay(args, key) for key in args.projects]
    if not all(results):
        raise SystemExit("Missing or duplicated workspace declarations")


if __name__ == "__main__":
    main()
