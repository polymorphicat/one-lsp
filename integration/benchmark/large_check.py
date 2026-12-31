"""Fail on per-call regressions against the pinned full-project One LSP run."""

import argparse
import json
from pathlib import Path

from large import CASES
from large_audit import RULES

BASE = Path(__file__).resolve().parent / "results/0.22.0-large-linux-x64"


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def load(path):
    return [json.loads(line) for line in path.read_text().splitlines()]


def check_cold(rows, *, strict=False):
    reference = {r["project"]: r for r in load(BASE / "cold.jsonl") if r["side"] == "one"}
    require(set(reference) == {*CASES, "sync"}, "incomplete baseline")
    seen = set()
    for r in rows:
        if r["side"] != "one":
            continue
        name = r["project"]
        prev = reference[name]
        key = (name, r["trial"])
        require(key not in seen, f"{key} duplicate trial")
        seen.add(key)
        case = CASES["rs" if name == "sync" else name]
        require(r["revision"] == case["revision"], f"{key} wrong revision")
        require(not r.get("failure") and not r.get("limit"), f"{key} incomplete")
        require(r["maxProcesses"] == 1, f"{key} unexpected process count")
        for field in ("firstHit", "referencesHit", "errorHit", "clearHit", "warmHits"):
            require(r[field] >= prev[field], f"{key} regressed on {field}")
        require(all(r[phase] is not None for phase in ("original", "broken", "restored")),
                f"{key} missing diagnostics")
        if strict:
            for field in ("firstHit", "referencesHit", "errorHit", "clearHit"):
                require(r[field] is True, f"{key} missed {field}")
            require(r["warmHits"] == 5, f"{key} missed warm query")
            require(r["restored"]["fileErrors"] <= r["original"]["fileErrors"],
                    f"{key} new errors left after repair")
            if name in ("rs", "sync"):
                require(r["original"]["fileErrors"] == 0 and r["broken"]["types"] == ["E0308"],
                        f"{key} unexpected Tokio diagnostics")
                require(r["refCount"] == 2, f"{key} wrong Tokio reference count")
    require({name for name, _ in seen} == set(reference), "missing cold trials")


def audit_points(rows):
    points = {}
    projects = set()
    for row in rows:
        name = row["project"]
        require(name not in projects and row["maxProcesses"] == 1, f"{name} duplicate or unexpected process")
        projects.add(name)
        for point in row["points"]:
            key = (name, *point["at"])
            require(key not in points, f"duplicate {key}")
            points[key] = point
        for label, expected in [("positive", True), ("negative", False)]:
            group = [p for p in row["points"] if p["expected"] == expected]
            counts = [len(group), sum(p["definition"] for p in group), sum(p["reverse"] for p in group)]
            require(row[label] == counts, f"{name} invalid {label} counts")
    require(projects == set(RULES), "missing audit projects")
    return points


def check_audit(rows, *, strict=False):
    prev = audit_points(load(BASE / "audit.jsonl"))
    actual = audit_points(rows)
    require(actual.keys() == prev.keys(), "different set of call sites")
    for key, point in actual.items():
        expected = prev[key]["expected"]
        require(point["expected"] == expected, f"{key} changed expectation")
        for kind in ("definition", "reverse"):
            if strict or prev[key][kind] == expected:
                require(point[kind] == expected, f"{key} regressed on {kind}")
    if strict:
        tokio = next(r for r in rows if r["project"] == "sync")
        expected = sorted(p["at"] for p in tokio["points"] if p["expected"])
        require(sorted(tokio["returnedLocations"]) == expected, "unexpected Tokio reference locations")
    totals = {}
    for label in ("positive", "negative"):
        totals[label] = [sum(counts) for counts in zip(*(row[label] for row in rows))]
    return totals


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("--cold", type=Path, required=True)
    p.add_argument("--audit", type=Path, required=True)
    p.add_argument("--strict", action="store_true", help="require all pinned calls and type edits to pass")
    args = p.parse_args()
    check_cold(load(args.cold), strict=args.strict)
    print(json.dumps(check_audit(load(args.audit), strict=args.strict)))
