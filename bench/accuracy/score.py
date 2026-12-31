"""Aggregate agreement over (query index, repository path, line, UTF-16 start)."""
from collections import Counter


def locations(reply, exclude=None):
    return {tuple(loc) for loc in reply["locations"] if loc[0] != exclude}


def metric(plan, native, one, method, other_files=False):
    counters = Counter({
        key: 0 for key in (
            "scored", "expected", "returned", "matched", "exact", "exactNonempty", "hit",
            "nativeEmpty", "oneEmpty", "nativeErrors", "oneErrors", "nativeTimeouts",
            "oneTimeouts", "nativeExternal", "oneExternal", "nativeMalformed", "oneMalformed",
            "nativeDuplicates", "oneDuplicates",
        )
    })
    per_symbol = []
    for query, control, candidate in zip(plan["queries"], native, one, strict=True):
        reference, actual = control[method], candidate[method]
        for label, reply in (("native", reference), ("one", actual)):
            counters[label + "Errors"] += int("error" in reply)
            counters[label + "Timeouts"] += int(reply.get("error") == "timeout")
            for field in ("external", "malformed", "duplicates"):
                counters[label + field.title()] += reply.get(field, 0)
        if "error" in reference or reference.get("malformed"):
            # No trustworthy reference set to compare against. Keep the failure visible.
            continue
        counters["scored"] += 1
        exclude = query["path"] if other_files else None
        expected = locations(reference, exclude)
        returned = locations(actual, exclude)
        common = expected & returned
        if expected:
            per_symbol.append(len(common) / len(expected))
        counters["expected"] += len(expected)
        counters["returned"] += len(returned)
        counters["matched"] += len(common)
        counters["nativeEmpty"] += int(not expected)
        counters["oneEmpty"] += int(not returned)
        counters["hit"] += int(bool(common))
        if expected == returned and "error" not in actual and not actual.get("malformed"):
            counters["exact"] += 1
            counters["exactNonempty"] += int(bool(expected))

    def ratio(denominator):
        value = counters[denominator]
        return round(counters["matched"] / value, 6) if value else None

    macro = round(sum(per_symbol) / len(per_symbol), 6) if per_symbol else None
    return dict(counters, precision=ratio("returned"), recall=ratio("expected"), macroRecall=macro)


def summarize(plan, native, one):
    for name in ("planSha256", "sourceSha256", "timeout"):
        if native[name] != one[name]:
            raise ValueError(f"cannot compare runs with different {name}")
    control = native["replies"]
    candidate = one["replies"]
    changed = []
    for index, (query, row) in enumerate(zip(plan["queries"], control, strict=True)):
        target = query["definition"]
        planned = (target["path"], target["line"], target["character"])
        if locations(row["definition"]) != {planned}:
            changed.append(index)
    return {
        "repo": plan["repo"], "revision": plan["revision"], "language": plan["language"],
        "seed": plan["seed"], "queries": len(plan["queries"]), "rejected": plan["rejected"],
        "planSha256": native["planSha256"], "sourceSha256": native["sourceSha256"],
        "timeout": native["timeout"], "nativeDefinitionDrift": changed,
        "native": native["server"], "one": one["server"],
        "definition": metric(plan, control, candidate, "definition"),
        "references": metric(plan, control, candidate, "references"),
        "otherFileReferences": metric(plan, control, candidate, "references", other_files=True),
    }
