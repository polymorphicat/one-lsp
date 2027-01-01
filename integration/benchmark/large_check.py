"""Fail on per-call regressions against the pinned full-project One LSP run."""

import argparse
import json
from pathlib import Path

from large import CASES, flags_for
from large_audit import RULES

BASE = Path(__file__).resolve().parent / "results/0.22.0-large-linux-x64"


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def load(path):
    return [json.loads(line) for line in path.read_text().splitlines()]


def check_targets(row, case, current):
    if "declaration" not in case or not current and "navigation" not in row:
        return None
    nav = row.get("navigation", {})
    require(nav.get("openedBody") is True, "missing open implementation")
    for role, key, prefix in [("caller", "caller", "call"), ("definition", "target", "def"),
                              ("declaration", "declaration", "decl")]:
        require(nav.get(role) == [case[key], case[prefix + "Line"], case[prefix + "Column"]],
                f"wrong {role} position")
    profile = nav.get("profile")
    require(profile in ("configured", "default") and nav.get("flags") == flags_for(case, profile),
            "wrong build flags")
    require(row.get("revision") == case["revision"], "wrong navigation revision")
    return nav


def check_cold(rows, *, strict=False, projects=None, side="one", current=False):
    reference = {r["project"]: r for r in load(BASE / "cold.jsonl") if r["side"] == "one"}
    require(set(reference) == {*CASES, "sync"}, "incomplete baseline")
    wanted = set(projects) if projects else set(reference)
    seen = set()
    for r in rows:
        if r["side"] != side or r["project"] not in wanted:
            continue
        name = r["project"]
        prev = reference[name]
        key = (name, r["trial"])
        require(key not in seen, f"{key} duplicate trial")
        seen.add(key)
        case = CASES["rs" if name == "sync" else name]
        require(r["revision"] == case["revision"], f"{key} wrong revision")
        require(not r.get("failure") and not r.get("limit"), f"{key} incomplete")
        if side == "one":
            require(r["maxProcesses"] == 1, f"{key} unexpected process count")
        nav = check_targets(r, case, current)
        if nav:
            require(nav["caller"] in nav.get("references", []) and r.get("referencesHit") is True,
                    f"{key} missing caller")
            require(nav.get("definitions") == [[nav["definition"]]] * 6, f"{key} wrong definition")
            require(nav.get("declarations") == [[nav["declaration"]]] and r.get("declarationHit") is True,
                    f"{key} wrong declaration")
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
    require({name for name, _ in seen} == wanted, "missing cold trials")


def audit_points(rows, wanted=None, side="one"):
    points = {}
    projects = set()
    for row in rows:
        name = row["project"]
        require(name not in projects and row.get("side", "one") == side and (side != "one" or row["maxProcesses"] == 1), f"{name} duplicate or unexpected process")
        projects.add(name)
        for point in row["points"]:
            key = (name, *point["at"])
            require(key not in points, f"duplicate {key}")
            points[key] = point
        for label, expected in [("positive", True), ("negative", False)]:
            group = [p for p in row["points"] if p["expected"] == expected]
            counts = [len(group), sum(p["definition"] for p in group), sum(p["reverse"] for p in group)]
            require(row[label] == counts, f"{name} invalid {label} counts")
    require(projects == (set(wanted) if wanted else set(RULES)), "missing audit projects")
    return points


def check_audit(rows, *, strict=False, projects=None, side="one", current=False):
    prev = audit_points(load(BASE / "audit.jsonl"))
    if projects:
        rows = [row for row in rows if row["project"] in projects]
        prev = {key: point for key, point in prev.items() if key[0] in projects}
    actual = audit_points(rows, projects, side)
    targets = {}
    for row in rows:
        name = row["project"]
        case = CASES["rs" if name == "sync" else name]
        nav = check_targets(row, case, current)
        if nav:
            targets[name] = (nav, row["returnedLocations"])
            for label, positive in [("positive", True), ("negative", False)]:
                count = sum(p["declaration"] for p in row["points"] if p["expected"] == positive)
                require(row[label + "Declarations"] == count, f"{name} invalid declaration count")
    require(actual.keys() == prev.keys(), "different set of call sites")
    for key, point in actual.items():
        expected = prev[key]["expected"]
        if key[0] in targets:
            nav, refs = targets[key[0]]
            active = list(key[1:]) not in CASES[key[0]]["inactive"][nav["profile"]]
            require(point["active"] == active, f"{key} changed preprocessor state")
            expected = expected and active
            for role in ("definition", "declaration"):
                result = point[role + "Targets"]
                require(result == ([nav[role]] if expected else []), f"{key} wrong {role}")
                require(point[role] == expected, f"{key} wrong {role} score")
            require((point["at"] in refs) == expected, f"{key} incorrect references")
        require(point["expected"] == expected, f"{key} changed expectation")
        for kind in ("definition", "reverse"):
            if strict or prev[key][kind] == expected:
                require(point[kind] == expected, f"{key} regressed on {kind}")
    if strict and (not projects or "sync" in projects):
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
    p.add_argument("--projects", nargs="+", choices=list(RULES), help="check only these projects")
    p.add_argument("--side", choices=["one", "native"], default="one")
    args = p.parse_args()
    options = dict(strict=args.strict, projects=args.projects, side=args.side, current=True)
    check_cold(load(args.cold), **options)
    print(json.dumps(check_audit(load(args.audit), **options)))
