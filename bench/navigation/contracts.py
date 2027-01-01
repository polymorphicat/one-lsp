"""Pinned requests and offline verification independent of server output."""
from hashlib import sha256
import json
from pathlib import Path

from .cases import CASES as ORIGINAL, Query
from .boundaries import BOUNDARIES
from .scoring import by_operation, compare, summary
from .supplement import ADDITIONAL
from .sources import METHODS, Mutation, PROJECTS, Project, prefix

CASES = {**ORIGINAL, **ADDITIONAL, **BOUNDARIES, **PROJECTS}
MODES = ("onDemand", "preload")
HERE = Path(__file__).resolve().parent


def fingerprint(key):
    if key in PROJECTS:
        return PROJECTS[key].digest
    files = ["cases.py"]
    if key in ADDITIONAL:
        files.append("supplement.py")
    if key in BOUNDARIES:
        files.append("boundaries.py")
    return sha256(b"".join((HERE / f).read_bytes() for f in files)).hexdigest()


def options_for(key, mode):
    return {"languages": list(CASES[key].languages), "indexMode": mode, "disableIndexCache": True}


def mutation(fixture):
    if isinstance(fixture, Project):
        return fixture.mutation
    if "unused" in fixture.tokens:
        upper = fixture.languages[0] in ("go", "csharp")
        return Mutation("call", "Draw" if upper else "draw", "Erase" if upper else "erase", ("definition",))


def edited_text(fixture, edit):
    name, line, column = fixture.tokens[edit.at]
    lines = fixture.files[name].splitlines(keepends=True)
    left = prefix(lines[line], column)
    right = lines[line][len(left):]
    if not right.startswith(edit.before):
        raise ValueError(f"expected {edit.before} at {name}:{line}")
    lines[line] = left + edit.after + right[len(edit.before):]
    return "".join(lines)


def edits(fixture):
    edit = mutation(fixture)
    if edit is None:
        return
    for method in edit.empty:
        yield "absent", Query(method, edit.at, (), "member only on an unrelated type")
    prior = next(q for q in fixture.queries if q.method == "definition" and q.at == edit.at)
    yield "restored", Query("definition", edit.at, prior.targets, "restored binding" if isinstance(fixture, Project)
                            else "restored interface member")


def first_request(fixture, method):
    return next(q for q in fixture.queries if q.method == method)


def check_rows(data, key, mode, server, first=None):
    fixture = CASES[key]
    if (data.get("first") != first or data["key"] != key or data["caseSha256"] != fingerprint(key)
            or data["version"] != server["version"] or data["executableSha256"] != server["sha256"]
            or data["options"] != options_for(key, mode)):
        raise ValueError(f"{mode}/{key}: changed inputs")
    queries = ([("source", first_request(fixture, first))] if first else
               [("source", query) for query in fixture.queries] + list(edits(fixture)))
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


def totals(rows):
    return {"summary": summary(rows), "byOperation": by_operation(rows)}


def verified(base, server):
    result = {}
    for mode in MODES:
        folder = base / mode
        rows, initial, projects = [], [], {}
        for key in CASES:
            data = json.loads((folder / f"{key}.json").read_bytes())
            cases = check_rows(data, key, mode, server)
            rows.extend(cases)
            if key not in PROJECTS:
                continue
            fresh = []
            for method in METHODS:
                single = json.loads((folder / "first" / method / f"{key}.json").read_bytes())
                fresh.extend(check_rows(single, key, mode, server, method))
            projects[key] = {**totals(cases), "first": summary(fresh)}
            initial.extend(fresh)
        for group, directory in ((rows, folder), (initial, folder / "first")):
            if totals(group) != json.loads((directory / "summary.json").read_bytes()):
                raise ValueError(f"{mode}: totals disagree with request records")
        result[mode] = {**totals(rows), "first": totals(initial), "projects": projects}
    return result
