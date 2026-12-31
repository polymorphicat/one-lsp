"""Compare navigation cost separately from reference-set equivalence."""
import argparse
import json
from pathlib import Path

from single_memory import CASES


def compare(rows):
    groups = {}
    for r in rows:
        project, side, mode = r["project"], r["side"], r["cacheMode"]
        if side not in ("one", "native") or mode not in ("new", "reuse"):
            raise ValueError("invalid side or cache mode")
        case = CASES["rs" if project == "sync" else project]
        if r["revision"] != case["revision"] or r["language"] != case["language"]:
            raise ValueError(f"wrong project revision or language for {project}")
        if r["spans"]["count"] != r["references"] or not r["references"]:
            raise ValueError(f"missing references for {project}")
        if side == "one" and (r["maxProcesses"] != 1 or r["repeatSpans"] != r["spans"]):
            raise ValueError(f"unexpected child process or unstable references for {project}")
        pair = groups.setdefault((project, mode), {})
        if side in pair:
            raise ValueError(f"duplicate {project} {side} {mode}")
        pair[side] = r
    if not groups:
        raise ValueError("no measurements")
    for (project, mode), pair in sorted(groups.items()):
        a, b = pair.get("one"), pair.get("native")
        matched = None
        if a and b:
            if (a["waitSeconds"] != b["waitSeconds"] or a["openedDeclaration"] != b["openedDeclaration"]
                    or a.get("openPair", False) != b.get("openPair", False)):
                raise ValueError(f"different measurement settings for {project}")
            matched = a["spans"] == b["spans"] == b["repeatSpans"]
        yield project, mode, matched, a, b


def report(rows):
    yield "| 工程 | 缓存 | 首跳 ms | 反查 ms | 合计 ms | 重复反查 ms | 峰值 MiB | 引用数 | 位置相同 |"
    yield "|---|---|---:|---:|---:|---:|---:|---:|---|"
    for name, mode, matched, a, b in compare(rows):
        def cell(field):
            def value(row):
                if row is None:
                    return "—"
                if field == "sum":
                    return f"{row['definitionMs'] + row['referencesMs']:.2f}"
                if field == "peakBytes":
                    return f"{row[field] / 2**20:.1f}"
                return str(row[field])
            return value(a) + " / " + value(b)
        columns = [cell(f) for f in ("definitionMs", "referencesMs", "sum", "repeatMs", "peakBytes", "references")]
        status = {True: "是", False: "否", None: "缺对照"}[matched]
        yield "| " + " | ".join([name, mode, *columns, status]) + " |"


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("results", type=Path, nargs="+")
    args = parser.parse_args()
    data = [json.loads(line) for p in args.results for line in p.read_text().splitlines()]
    print("\n".join(report(data)))
