"""Pinned requests and offline verification independent of server output."""
from hashlib import sha256
import json
from pathlib import Path

from .cases import CASES as ORIGINAL, Query
from .boundaries import BOUNDARIES
from .scoring import by_operation, compare, summary
from .supplement import ADDITIONAL

CASES = {**ORIGINAL, **ADDITIONAL, **BOUNDARIES}
MODES = ("onDemand", "preload")
HERE = Path(__file__).resolve().parent


def fingerprint(key):
    files = ["cases.py"]
    if key in ADDITIONAL:
        files.append("supplement.py")
    if key in BOUNDARIES:
        files.append("boundaries.py")
    return sha256(b"".join((HERE / f).read_bytes() for f in files)).hexdigest()


def options_for(key, mode):
    return {"languages": list(CASES[key].languages), "indexMode": mode, "disableIndexCache": True}


def edits(fixture):
    if "unused" in fixture.tokens:
        yield "absent", Query("definition", "call", (), "member only on an unrelated type")
        yield "restored", Query("definition", "call", ("prototype",), "restored interface member")


def check_rows(data, key, mode, server):
    fixture = CASES[key]
    if (data["key"] != key or data["caseSha256"] != fingerprint(key)
            or data["version"] != server["version"] or data["executableSha256"] != server["sha256"]
            or data["options"] != options_for(key, mode)):
        raise ValueError(f"{mode}/{key}: changed inputs")
    queries = [("source", query) for query in fixture.queries] + list(edits(fixture))
    for (stage, query), row in zip(queries, data["rows"], strict=True):
        if (row["method"] != query.method or row["stage"] != stage
                or row["at"] != query.at or row["label"] != query.label
                or tuple(row["site"]) != fixture.tokens[query.at]
                or query.method not in data["advertised"] or row["advertised"] is not True):
            raise ValueError(f"{mode}/{key}: changed request at {query.at}")
        actual = compare(fixture.expected(query), row["reply"])
        if (actual["status"] != "exact" or row["status"] != actual["status"]
                or any([tuple(p) for p in row[k]] != actual[k] for k in ("expected", "extra", "missing"))):
            raise ValueError(f"{mode}/{key}: {query.method} at {query.at} ({stage}) failed verification")
    if data["summary"] != summary(data["rows"]) or data["byOperation"] != by_operation(data["rows"]):
        raise ValueError(f"{mode}/{key}: incorrect totals")
    return data["rows"]


def verified(base, server):
    result = {}
    for mode in MODES:
        rows = []
        for key in CASES:
            data = json.loads((base / mode / f"{key}.json").read_bytes())
            rows.extend(check_rows(data, key, mode, server))
        result[mode] = {"summary": summary(rows), "byOperation": by_operation(rows)}
        if result[mode] != json.loads((base / mode / "summary.json").read_bytes()):
            raise ValueError(f"{mode}: totals disagree with request records")
    return result
