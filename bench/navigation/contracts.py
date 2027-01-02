"""Pinned requests and offline verification independent of server output."""
from hashlib import sha256
import gzip
import json
from pathlib import Path

from .cases import CASES as ORIGINAL, Query
from .boundaries import BOUNDARIES
from .scoring import by_operation, compare, summary
from .supplement import ADDITIONAL
from .swift import SWIFT
from .haskell import HASKELL
from .sources import METHODS, Mutation, PROJECTS, Project, prefix

LANGUAGE_CASES = {"swift": SWIFT, "haskell": HASKELL}
CASES = {**ORIGINAL, **LANGUAGE_CASES, **ADDITIONAL, **BOUNDARIES, **PROJECTS}
MODES = ("onDemand", "preload")
SESSIONS = {"workspace": "jumps", "snapshot": "snapshots", "pinned": "pinned"}
HERE = Path(__file__).resolve().parent


def fingerprint(key):
    if key in PROJECTS:
        return PROJECTS[key].digest
    files = ["cases.py"]
    if key in LANGUAGE_CASES:
        files.append(key + ".py")
    if key in ADDITIONAL:
        files.append("supplement.py")
    if key in BOUNDARIES:
        files.append("boundaries.py")
    return sha256(b"".join((HERE / f).read_bytes() for f in files)).hexdigest()


def options_for(key, mode):
    return {"languages": list(CASES[key].languages), "indexMode": mode, "disableIndexCache": True}


def session_identity(kind, mode):
    result = {"indexMode": mode}
    if kind != "workspace":
        result.update(oneLspSnapshotFiles=True, oneLspGitBlobs=True)
    if kind == "pinned":
        # A pinned connection is the only one that can negotiate coverage.
        result["referenceCoverageVersion"] = 1
    return result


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
        yield "absent", Query(method, edit.at, (), "no binding at this position")
    for method in edit.restore:
        prior = next(q for q in fixture.queries if q.method == method and q.at == edit.at)
        yield "restored", Query(method, edit.at, prior.targets, "restored binding" if isinstance(fixture, Project)
                                else "restored interface member")


def isolated(fixture):
    """Every pre-edit position gets its own process, including repeated methods."""
    return {f"{i:03d}-{q.method}": q for i, q in enumerate(fixture.queries)}


def revision(fixture, stage):
    files = fixture.files
    if stage == "absent":
        edit = mutation(fixture)
        files = {**files, fixture.tokens[edit.at][0]: edited_text(fixture, edit)}
    return files


def manifest(files):
    result = {}
    for name, src in files.items():
        # Tool-only files are neither source nor eligible snapshot config.
        if name.endswith((".csproj", "compile_flags.txt", "composer.json")):
            continue
        data = src.encode("utf-8")
        result[name] = sha256(f"blob {len(data)}\0".encode() + data).hexdigest()
    return result


def stages(fixture, first):
    if first is not None:
        return {"source": [isolated(fixture)[first]]}
    result = {"source": list(fixture.queries)}
    for stage, query in edits(fixture):
        result.setdefault(stage, []).append(query)
    return result


def check_rows(data, key, mode, server, first=None, *, kind="workspace"):
    fixture = CASES[key]
    if (data.get("first") != first or data["key"] != key or data["caseSha256"] != fingerprint(key)
            or data["version"] != server["version"] or data["executableSha256"] != server["sha256"]
            or data["options"] != options_for(key, mode)):
        raise ValueError(f"{mode}/{key}: changed inputs")
    expected = stages(fixture, first)
    blobs = {stage: manifest(revision(fixture, stage)) for stage in expected} if kind == "pinned" else None
    if (data.get("session") != kind or data.get("blobs") != blobs
            or data.get("negotiated") != session_identity(kind, mode)):
        raise ValueError(f"{mode}/{key}: unexpected session or revision")
    queries = [(stage, q) for stage, qs in expected.items() for q in qs]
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


def record_names():
    for mode in MODES:
        yield f"{mode}/summary.json"
        yield f"{mode}/first/summary.json"
        for key in CASES:
            yield f"{mode}/{key}.json"
            for attempt in isolated(CASES[key]):
                yield f"{mode}/first/{attempt}/{key}.json"


def records(base):
    """Read only known files. Portable archives are JSON maps, never extracted."""
    if base.is_dir():
        return {name: json.loads((base / name).read_bytes()) for name in record_names()}
    with gzip.open(base.with_suffix(".json.gz"), "rt", encoding="utf-8") as stream:
        return json.load(stream)


def verified(base, server, kind="workspace"):
    return verify_records(records(base), server, kind)


def verify_sessions(runs, server):
    """Each transport must independently meet every handwritten expectation."""
    workspace = verify_records(runs["workspace"], server)
    for kind in ("snapshot", "pinned"):
        if verify_records(runs[kind], server, kind) != workspace:
            raise ValueError(f"{kind}: inconsistent totals across sessions")
    return workspace


def session_records(base):
    return {kind: records(base / folder) for kind, folder in SESSIONS.items()}


def verify_records(runs, server, kind="workspace"):
    if kind not in SESSIONS:
        raise ValueError("unknown navigation session")
    if set(runs) != set(record_names()):
        raise ValueError("missing or unexpected navigation records")
    result = {}
    for mode in MODES:
        rows, initial, projects = [], [], {}
        for key in CASES:
            cases = check_rows(runs[f"{mode}/{key}.json"], key, mode, server, kind=kind)
            rows.extend(cases)
            fresh = []
            for attempt in isolated(CASES[key]):
                single = runs[f"{mode}/first/{attempt}/{key}.json"]
                fresh.extend(check_rows(single, key, mode, server, attempt, kind=kind))
            projects[key] = {**totals(cases), "first": summary(fresh)}
            initial.extend(fresh)
        for group, directory in ((rows, mode), (initial, f"{mode}/first")):
            if totals(group) != runs[f"{directory}/summary.json"]:
                raise ValueError(f"{mode}: totals disagree with request records")
        result[mode] = {**totals(rows), "first": totals(initial), "projects": projects}
    return result
