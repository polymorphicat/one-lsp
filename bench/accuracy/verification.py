"""Offline, fail-closed scoring for paired position and edit replays."""
from collections import Counter
from hashlib import sha256

POSITIVE = ("initial", "restored", "reopened")
NEGATIVE = ("absent", "removed")


def mutation(text, query, number):
    """Operate in protocol UTF-16 units. Keep the original cursor at the call start."""
    lines = text.split("\n")
    line = lines[query["line"]]
    offset = query["character"] * 2
    prefix = line.encode("utf-16-le")[:offset].decode("utf-16-le")
    symbol = query["symbol"]
    if not line.startswith(symbol, len(prefix)):
        raise ValueError(f"call site no longer matches query {number}")
    replacement = "oneLspAbsent" + sha256(f"{number}/{symbol}".encode()).hexdigest()[:18]
    if replacement in text:
        raise ValueError("probe spelling collides with caller")
    lines[query["line"]] = prefix + replacement + line[len(prefix) + len(symbol):]
    return "\n".join(lines)


def exact(reply, target=None):
    if "error" in reply or reply.get("malformed") or reply.get("external"):
        return False
    expected = [(target["path"], target["line"], target["character"])] if target else []
    return not reply.get("duplicates") and [tuple(x) for x in reply["locations"]] == expected


def assess(queries, rows):
    stats = Counter({name: 0 for name in (*POSITIVE, *NEGATIVE, "wrong", "falseJump",
                                        "errors", "unresolved", "exactAll", "unstable")})
    failed = []
    for i, (q, row) in enumerate(zip(queries, rows, strict=True)):
        if set(row) != set(POSITIVE + NEGATIVE):
            raise ValueError(f"incomplete query {i}")
        issues = []
        for step in POSITIVE + NEGATIVE:
            answer = row[step]
            target = q["definition"] if step in POSITIVE else None
            if exact(answer, target):
                stats[step] += 1
                continue
            issues.append(step)
            if "error" in answer or answer.get("malformed"):
                stats["errors"] += 1
            elif step in NEGATIVE:
                stats["falseJump"] += 1
            elif exact(answer):
                stats["unresolved"] += 1
            else:
                stats["wrong"] += 1
        if any(row[k] != row["initial"] for k in POSITIVE[1:]):
            stats["unstable"] += 1
        if issues:
            failed.append({"index": i, "stages": issues})
        else:
            stats["exactAll"] += 1
    return dict(stats, total=len(queries), failed=failed)


def safe(result):
    return not any(result[field] for field in ("wrong", "falseJump", "unstable", "errors"))


def search_queries(plan):
    # Include repeated, case-varied, absent, and broad queries at the end.
    keys = list(dict.fromkeys(q["symbol"] for q in plan["queries"] if len(q["symbol"]) >= 4))[:12]
    return [*keys, *[x.swapcase() for x in keys], "oneLspMissingWorkspaceName", keys[0][:3],
            keys[0][:2], "_", keys[0][:3].swapcase()]


def compare_search(queries, lazy, full):
    for name, left, right in zip(queries, lazy, full, strict=True):
        if left["query"] != right["query"] or right["query"] != name:
            raise ValueError("search order changed")
        if right["loaded"] != right["available"] or right["available"] != left["available"]:
            raise ValueError("preload did not cover the same full set of files")
        if (left["hash"], left["count"]) != (right["hash"], right["count"]):
            raise ValueError(f"different symbols for {name}")


def reference_probes(queries, native, one):
    """Find every in-project reference returned by only One LSP, retaining query identity."""
    result = []
    for index, (query, control, candidate) in enumerate(zip(queries, native, one, strict=True)):
        ref, got = control["references"], candidate["references"]
        if "error" in ref or ref.get("malformed"):
            continue  # Same denominator as score.metric. Report control failures separately.
        extra = set(map(tuple, got["locations"])) - set(map(tuple, ref["locations"]))
        for path, line, character in extra:
            result.append({"query": index, "site": {"path": path, "line": line, "character": character},
                           "expected": query["definition"]})
    return sorted(result, key=lambda p: (p["site"]["path"], p["site"]["line"],
                                          p["site"]["character"], p["query"]))


def roundtrip_probes(queries, one):
    """Cover all reported references, including native failures, with a fresh server."""
    baseline = []
    for q, row in zip(queries, one, strict=True):
        refs = row["references"]
        site = (q["path"], q["line"], q["character"])
        if ("error" in refs or refs.get("malformed") or refs.get("duplicates") or
                site not in set(map(tuple, refs["locations"]))):
            raise ValueError(f"missing or malformed reference for {q['symbol']} at {site}")
        baseline.append({"references": {"locations": []}})
    return reference_probes(queries, baseline, one)


def review_probes(probes, rows):
    """A reverse lookup is independent evidence. Never change the original precision or recall."""
    counts = Counter({name: 0 for name in ("confirmed", "different", "empty", "ambiguous",
                                           "external", "errors")})
    for probe, row in zip(probes, rows, strict=True):
        if probe != row["probe"]:
            raise ValueError("wrong site or target in reverse lookup")
        reply = row["reply"]
        if "error" in reply or reply.get("malformed"):
            counts["errors"] += 1
        elif reply.get("external"):
            counts["external"] += 1
        elif exact(reply, probe["expected"]):
            counts["confirmed"] += 1
        elif exact(reply):
            counts["empty"] += 1
        elif len(reply["locations"]) != 1 or reply.get("duplicates"):
            counts["ambiguous"] += 1
        else:
            counts["different"] += 1
    return dict(counts, total=len(probes))


def check_routes(queries, replies, external):
    """The coverage gate also rejects abstentions at established in-project targets."""
    positives = negatives = 0
    for i, (query, row) in enumerate(zip(queries, replies, strict=True)):
        for step in POSITIVE + NEGATIVE:
            expected = query["definition"] if step in POSITIVE and i not in external else None
            if not exact(row[step], expected):
                raise ValueError(f"unexpected routing at {query['path']}:{query['line'] + 1}, {step}")
            if expected:
                positives += 1
            else:
                negatives += 1
    return {"positive": positives, "negative": negatives}


def strict_module_paths(queries, control):
    """Apply the pinned Kong module manifest without altering the original LuaLS comparison."""
    external = []
    for i, (query, response) in enumerate(zip(queries, control, strict=True)):
        if exact(response["definition"], query["definition"]):
            continue
        if not exact(response["definition"]):
            raise ValueError(f"unexpected alternative Lua target {i}")
        external.append(i)
    return external


def assess_outline(queries, rows):
    """A parent or neighboring member is a miss, even on the expected line."""
    failed = []
    for i, (query, row) in enumerate(zip(queries, rows, strict=True)):
        target = query["definition"]
        position = [target["line"], target["character"]]
        items = row["initial"]
        if (row["path"] != target["path"] or row["removed"] != 0
                or len(items) != 1 or items != row["restored"]):
            failed.append(i)
            continue
        item = items[0]
        start, end = item["selection"]
        left, right = item["extent"]
        if (start != position or not item["name"] or item["token"] != item["name"]
                or not left <= start < end <= right or item["selection"] == item["extent"]
                or end != [start[0], start[1] + len(item["name"].encode("utf-16-le")) // 2]):
            failed.append(i)
    return {"passed": len(queries) - len(failed), "total": len(queries), "failed": failed}
