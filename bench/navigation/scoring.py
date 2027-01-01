"""Set-wise scoring shared by handwritten and audited navigation tests."""
from collections import Counter


def compare(expected, answer):
    expected = set(map(tuple, expected))
    returned = set(map(tuple, answer.get("locations", [])))
    missing = expected - returned
    extra = returned - expected
    if answer.get("unsupported"):
        status = "unsupported"
    elif "error" in answer:
        status = "error"
    elif answer.get("malformed") or answer.get("duplicates"):
        status = "invalid"
    elif extra or answer.get("external"):
        status = "wrong" if missing else "extra"
    elif missing:
        status = "partial" if returned else "empty"
    else:
        status = "exact"
    return {"status": status, "expected": sorted(expected),
            "missing": sorted(missing), "extra": sorted(extra)}


def summary(rows):
    totals = Counter()
    for row in rows:
        n = len(row["expected"])
        totals["requests"] += 1
        totals[row["status"]] += 1
        totals["zero" if not n else "one" if n == 1 else "many"] += 1
        totals["expected"] += n
        totals["missingSites"] += len(row["missing"])
        totals["extraSites"] += len(row["extra"]) + row["reply"].get("external", 0)
    return dict(totals)
