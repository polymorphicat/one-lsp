"""Verify the exact declaration token and body in negotiated document symbols."""
import argparse
from collections import defaultdict
import gzip
from hashlib import sha256
import json
from pathlib import Path

from probes import HERE, PROJECTS, point, save, session
from large import changed
from run import describe, validate
from verification import assess_outline


def bounds(position):
    return [position["line"], position["character"]]


def candidates(symbols, lines, positions):
    """Keep every candidate at the planned cursor, including exact duplicates."""
    matches = defaultdict(list)
    stack = list(symbols)
    while stack:
        item = stack.pop()
        stack.extend(item.get("children", ()))
        selection = item["selectionRange"]
        start, end = bounds(selection["start"]), bounds(selection["end"])
        if tuple(start) not in positions:
            continue
        text = ""
        if start[0] == end[0] and 0 <= start[0] < len(lines):
            data = lines[start[0]].encode("utf-16-le")
            if 0 <= start[1] < end[1] <= len(data) // 2:
                text = data[2 * start[1]:2 * end[1]].decode("utf-16-le")
        area = item["range"]
        matches[tuple(start)].append({
            "name": item["name"], "token": text, "selection": [start, end],
            "extent": [bounds(area["start"]), bounds(area["end"])]})
    return matches


def run(args, key):
    raw = (args.plans / (key + ".json")).read_bytes()
    plan = json.loads(raw)
    root = (args.sources / key).resolve()
    results = [{"path": q["definition"]["path"]} for q in plan["queries"]]
    proof = {"planSha256": sha256(raw).hexdigest(), "sourceSha256": validate(root, key, plan),
             "server": describe(key, args.one_lsp), "replies": results}
    by_file = defaultdict(dict)
    for i, q in enumerate(plan["queries"]):
        target = q["definition"]
        by_file[target["path"]][tuple(bounds(target))] = i
    with session(root, key, args.out / "logs", args.one_lsp, hierarchical=True) as client:
        for path, positions in by_file.items():
            text = (root / path).read_text(encoding="utf-8")
            lines = text.split("\n")
            loc = point(root, {"path": path, "line": 0, "character": 0})
            client.open(loc)
            for version, stage in enumerate(("initial", "removed", "restored"), 1):
                if version > 1:
                    changed(client, loc, version, "" if stage == "removed" else text)
                items = client.ask("textDocument/documentSymbol", {"textDocument": loc["textDocument"]},
                                   args.timeout)
                if client.last_error or not isinstance(items, list):
                    raise ValueError(f"{key}/{path} {stage} failed to return a symbol array")
                if stage == "removed":
                    for i in positions.values():
                        results[i][stage] = len(items)
                else:
                    found = candidates(items, lines, positions)
                    for cursor, i in positions.items():
                        results[i][stage] = found[cursor]
            client.release(loc)
    summary = assess_outline(plan["queries"], results)
    dest = args.out / "raw" / (key + ".json.gz")
    dest.parent.mkdir(exist_ok=True, parents=True)
    dest.write_bytes(gzip.compress(json.dumps(proof, separators=(",", ":")).encode(), mtime=0))
    save(args.out / "summary" / (key + ".json"), summary)
    print(key, summary, flush=True)
    return not summary["failed"]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--plans", type=Path, default=HERE / "plans")
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--one-lsp", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--projects", nargs="+", choices=PROJECTS, default=list(PROJECTS))
    parser.add_argument("--timeout", type=int, default=90)
    args = parser.parse_args()
    passed = [run(args, key) for key in args.projects]
    if not all(passed):
        raise SystemExit("incomplete document symbols")


if __name__ == "__main__":
    main()
