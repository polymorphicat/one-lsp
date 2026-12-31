"""Require workspace symbols from demand loading to equal full indexing."""
import argparse
from contextlib import closing
from hashlib import sha256
import json
from pathlib import Path
from time import monotonic

from probes import Client, HERE, PROJECTS, initialize, relative, save
from run import describe, validate
from verification import compare_search, search_queries


def fingerprint(items, root):
    rows = []
    for item in items:
        loc = item["location"]
        path = relative(root, loc["uri"])
        if not path:
            raise ValueError("expected a workspace symbol")
        rows.append([path, item["kind"], item["name"], item.get("containerName"), loc["range"]])
    canonical = sorted(json.dumps(row, sort_keys=True) for row in rows)
    return sha256(json.dumps(canonical).encode()).hexdigest()


def observe(binary, root, key, mode, names, out):
    path = out / "logs" / f"{key}-{mode}.log"
    path.parent.mkdir(exist_ok=True, parents=True)
    observations = []
    with path.open("w") as log, closing(Client([str(binary), "--stdio"], root, log)) as client:
        initialize(client, PROJECTS[key]["language"], "one", mode, disable_cache=True)
        for name in names:
            start = monotonic()
            answer = client.ask("workspace/symbol", {"query": name}, 180)
            cost = monotonic() - start
            if client.last_error or not isinstance(answer, list):
                raise ValueError(f"{key}: workspace/symbol did not return a list")
            status = client.ask("oneLsp/status", {}, 60)
            if client.last_error or status["failed"] != 0:
                raise ValueError(f"{key}: incomplete search")
            observations.append({"query": name, "count": len(answer), "hash": fingerprint(answer, root),
                                 "loaded": status["loaded"], "available": status["discovered"],
                                 "elapsedMs": round(1000 * cost, 3)})
    return observations


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--one-lsp", type=Path, required=True)
    parser.add_argument("--plans", type=Path, default=HERE / "plans")
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--projects", nargs="+", choices=PROJECTS, default=list(PROJECTS))
    args = parser.parse_args()
    binary = args.one_lsp.resolve()
    for key in args.projects:
        root = (args.sources / key).resolve()
        data = (args.plans / f"{key}.json").read_bytes()
        plan = json.loads(data)
        names = search_queries(plan)
        results = {"server": describe(key, binary), "sourceSha256": validate(root, key, plan),
                   "planSha256": sha256(data).hexdigest()}
        for mode in ("onDemand", "preload"):
            results[mode] = observe(binary, root, key, mode, names, args.out)
        save(args.out / f"{key}.json", results)
        compare_search(names, results["onDemand"], results["preload"])
        print(f"{key} search {len(names)}/{len(names)} identical symbol sets", flush=True)


if __name__ == "__main__":
    main()
