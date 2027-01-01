"""Order-independent scoring of exact navigation target sets."""
from collections import Counter


def compare(expected, answer):
    """An open request cannot be satisfied by an error, duplicate or an unrelated site."""
    expected = set(map(tuple, expected))
    positions = answer.get("locations")
    valid = isinstance(positions, list) and all(
        isinstance(site, (tuple, list)) and len(site) == 3 and isinstance(site[0], str) and site[0]
        and all(type(v) is int and 0 <= v < 2**31 for v in site[1:])
        for site in positions)
    returned = set(map(tuple, positions)) if valid else set()
    missing = expected - returned
    extra = returned - expected
    if answer.get("unsupported"):
        status = "unsupported"
    elif "error" in answer:
        status = "error"
    elif (not valid or answer.get("malformed") or answer.get("duplicates")
          or len(positions) != len(returned)
          or any(type(answer.get(k, 0)) is not int or answer.get(k, 0) < 0
                 for k in ("malformed", "duplicates", "external"))):
        status = "invalid"
    elif extra or answer.get("external"):
        status = "wrong" if missing else "extra"
    elif missing:
        status = "partial" if returned else "empty"
    else:
        status = "exact"
    return {
        "status": status, "expected": sorted(expected),
        "missing": sorted(missing), "extra": sorted(extra),
    }


def cardinality(expected):
    if not expected:
        return "zero"
    return "one" if len(expected) == 1 else "many"


def summary(rows):
    totals = Counter()
    for row in rows:
        totals["requests"] += 1
        totals[row["status"]] += 1
        totals[cardinality(row["expected"])] += 1
        totals["expected"] += len(row["expected"])
        totals["missingSites"] += len(row["missing"])
        totals["extraSites"] += len(row["extra"]) + row["reply"].get("external", 0)
    return dict(totals)


def by_operation(rows):
    cells = {}
    for row in rows:
        label = f"{row['method']}/{cardinality(row['expected'])}"
        counts = cells.setdefault(label, Counter())
        counts["requests"] += 1
        counts[row["status"]] += 1
    return {label: dict(cell) for label, cell in sorted(cells.items())}


def passed(rows, require_all):
    if not any(row["status"] != "unsupported" for row in rows):
        return False
    allowed = {"exact"} if require_all else {"exact", "unsupported"}
    return all(row["status"] in allowed for row in rows)
