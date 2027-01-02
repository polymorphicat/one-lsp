"""Count original navigation evidence independently of repeats. Python 3.11+."""
import argparse
from collections import Counter, defaultdict
from dataclasses import dataclass, field
from hashlib import sha256
import gzip
import json
from pathlib import Path, PurePosixPath
import re
import sys

METHODS = ("definition", "declaration", "typeDefinition", "implementation", "references")
SCOPES = ("real", "fixture", "build")
MODES = ("onDemand", "preload")
SESSIONS = ("workspace", "snapshot", "pinned")
STAGES = ("source", "first", "absent", "restored")
BUILD = {
    "source-cmake-include": "CMake include", "source-maven-property": "Maven property",
    "source-gradle-task": "Gradle Groovy task", "source-gradle-kts-task": "Gradle Kotlin task",
    "source-kts": "Gradle Kotlin script",
}
# These cells had evidence in every language in the original wave. They are a
# frozen descriptive baseline. No unobserved method is presumed applicable.
CORE = (("real", "definition", 1), ("real", "declaration", 1),
        ("fixture", "definition", 1), ("fixture", "declaration", 1), ("fixture", "references", 2))
FIELDS = {"scope", "language", "project", "revision", "site", "method", "stage", "mode",
          "session", "expected", "reply", "serverSha256", "evidence"}


def require(value, message):
    if not value:
        raise ValueError(message)


def fingerprint(data):
    return sha256(data).hexdigest()


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False, allow_nan=False).encode()


def position(site):
    require(isinstance(site, (list, tuple)) and len(site) == 3, "invalid location")
    name, line, column = site
    require(isinstance(name, str) and name and "\\" not in name and ":" not in name
            and not name.startswith("/") and PurePosixPath(name).as_posix() == name
            and ".." not in PurePosixPath(name).parts and name != "." and name.isprintable()
            and all(type(v) is int and 0 <= v < 2**31 for v in (line, column)), "invalid location")
    return tuple(site)


def origin(key, languages, site):
    if key in BUILD:
        return "build", key
    if len(languages) == 1:
        return "fixture", languages[0]
    suffix = PurePosixPath(site[0]).suffix
    require(set(languages) == {"java", "kotlin"} and suffix in (".java", ".kt"), "unknown mixed fixture")
    return "fixture", "kotlin" if suffix == ".kt" else "java"


@dataclass
class Scenario:
    scope: str
    language: str
    project: str
    revision: str
    site: tuple
    method: str
    kind: str = "unspecified"
    verified_unused: bool = False
    flags: tuple = ()
    expected: tuple = None
    # The only scoring unit is the original request. Record all other
    # observations by session, mode, stage and exact-set verdict.
    observations: Counter = field(default_factory=Counter)
    discrepancies: list = field(default_factory=list)
    evidence: set = field(default_factory=set)

    @property
    def cardinality(self):
        return min(len(self.expected), 2)

    def add(self, targets, evidence, session, mode, stage, verdict):
        if stage != "absent":
            if self.expected is None:
                self.expected = targets
            require(self.expected == targets, "conflicting expected destinations")
        else:
            require(not targets, "absent request has nonempty expectation")
        status = verdict["status"]
        if status != "exact":
            self.discrepancies.append({"session": session, "mode": mode, "stage": stage, "status": status,
                                       "missing": [position(p) for p in verdict["missing"]],
                                       "extra": [position(p) for p in verdict["extra"]]})
        self.observations[(session, mode, stage, status)] += 1
        self.evidence.add(evidence)

    def check(self, at_position):
        sources = {(s, m) for s, m, stage, _ in self.observations if stage == "source"}
        # The C fixture probes implementation at the caller only after editing
        # it. This is stability evidence but never a new operation or position.
        require(all((s, m) in (at_position if phase == "absent" else sources)
                    for s, m, phase, _ in self.observations),
                "a replay has no matching source in this session and mode")

    def original_configs(self):
        return {(s, mode) for s, mode, phase, status in self.observations if phase == "source"}

    def exact(self):
        if self.expected is None:
            return None
        return all(status == "exact" for _, _, stage, status in self.observations if stage == "source")

    def export(self):
        return {"scope": self.scope, "language": self.language, "project": self.project, "kind": self.kind,
                "verifiedUnusedReference": self.verified_unused,
                **({"fallbackFlags": list(self.flags)} if self.flags else {}),
                "revision": self.revision, "site": self.site, "method": self.method,
                "expected": self.expected, "exact": self.exact(), "evidence": sorted(self.evidence),
                "observations": [[*key, value] for key, value in sorted(self.observations.items())],
                "discrepancies": sorted(self.discrepancies, key=canonical)}


class Ledger:
    def __init__(self, server, languages, compare):
        self.server = server
        self.languages = languages
        self.compare = compare
        self.revisions = {}
        self.cases = {}
        self.owners = {}
        self.fixture_projects = {}
        self.kinds = {}
        self.extra = Counter()

    def add(self, data, *, imported=False):
        require(FIELDS <= set(data) <= FIELDS | {"kind", "includeDeclaration", "fallbackFlags"} and
                data["serverSha256"] == self.server, "unexpected row keys or server hash")
        kind = data.get("kind", "unspecified")
        require(kind in ("comment", "use", "inactive", "unused", "unspecified"), "unknown source position kind")
        require(data.get("includeDeclaration", False) is False, "references must exclude declarations")
        scope, language, project, revision = (data[k] for k in ("scope", "language", "project", "revision"))
        require(scope in SCOPES and (scope == "build" and language in BUILD and not imported
                or scope != "build" and language in self.languages), "unknown scope or language")
        require(re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9._-]*(/[a-zA-Z0-9][a-zA-Z0-9._-]*)?", project)
                and ((scope == "real") == ("/" in project)), "invalid project label")
        require(re.fullmatch(r"[a-f0-9]{64}" if scope != "real" else r"[a-f0-9]{40}([a-f0-9]{24})?", revision),
                "invalid revision")
        require(re.fullmatch(r"[a-zA-Z0-9_.-]{1,120}", data["evidence"]), "invalid evidence ID")
        if scope == "real":
            project = project.lower()
        else:
            require(self.fixture_projects.setdefault(revision, project) == project,
                    "same fixture content appears under different labels")
        require(self.revisions.setdefault((scope, project), revision) == revision, "mixed project revisions")
        marked_http = (imported and scope == "real" and language == "c" and project == "curl/curl"
                       and data["evidence"] == "contrast-c" and kind == "unused")
        if marked_http:
            require(data.get("fallbackFlags") == ["-UCURL_DISABLE_HTTP"],
                    "explicit HTTP setting required at the curl declaration")
        else:
            require("fallbackFlags" not in data, "C configuration matrix belongs in separate evidence")
        flags = tuple(data.get("fallbackFlags", []))
        method, stage, session, mode = (data[k] for k in ("method", "stage", "session", "mode"))
        require(method in METHODS and mode in MODES and session in SESSIONS and stage in STAGES,
                "unknown operation or schedule")
        site = position(data["site"])
        require(self.owners.setdefault((scope, project, site), language) == language,
                "origin assigned to multiple languages")
        require(isinstance(data["expected"], (tuple, list)), "invalid expected set")
        targets = tuple(sorted(position(x) for x in data["expected"]))
        require(len(targets) == len(set(targets)), "repeated expected location")
        if kind in ("comment", "inactive"):
            require(not targets, "comment and inactive-branch queries require an empty expectation")
        if kind == "unused" and method == "references":
            require(not targets, "unused declaration must expect zero references")
        if kind != "unspecified":
            require(self.kinds.setdefault((scope, project, site), kind) == kind, "conflicting position kind")
        reply = data["reply"]
        require(isinstance(reply, dict), "missing reply")
        if imported:
            require(set(reply) <= {"locations", "duplicates", "external", "malformed", "unsupported", "error"}
                    and isinstance(reply.get("unsupported", False), bool)
                    and ("locations" in reply or "error" in reply or reply.get("unsupported")),
                    "unknown reply format")
        verdict = self.compare(targets, reply)
        if imported:
            self.extra[verdict["status"]] += 1
        case_key = (scope, project, site, method)
        if case_key not in self.cases:
            self.cases[case_key] = Scenario(scope, language, project, revision, site, method, flags=flags)
        require(self.cases[case_key].flags == flags, "multiple build settings on one query")
        self.cases[case_key].add(targets, data["evidence"], session, mode, stage, verdict)

    def checked(self):
        at_position = defaultdict(set)
        for key, item in self.cases.items():
            at_position[key[:-1]].update((s, m) for s, m, phase, _ in item.observations if phase == "source")
        for key, item in self.cases.items():
            item.check(at_position[key[:-1]])
            item.kind = self.kinds.get(key[:-1], "unspecified")
            if item.kind == "unused" and item.method == "references" and item.expected == ():
                definition = self.cases.get((*key[:-1], "definition"))
                item.verified_unused = bool(definition and definition.flags == item.flags
                                            and definition.expected == (item.site,)
                                            and definition.exact() and item.exact() and
                                            item.original_configs() <= definition.original_configs())
        return [self.cases[k] for k in sorted(self.cases)]


def summarize(items):
    buckets = Counter()
    method_mix = {name: [0, 0, 0] for name in METHODS}
    exact_mix = {name: [0, 0, 0] for name in METHODS}
    at_site = defaultdict(set)
    typed_sites = defaultdict(set)
    typed_zero = defaultdict(set)
    typed_zero_pairs = Counter()
    verified_unused = set()
    cross_files = defaultdict(list)
    kinds = Counter()
    requests = Counter()
    exact = Counter()
    per_config = Counter()
    errors = Counter()
    unique_in_config = Counter()
    exact_in_config = Counter()
    for row in items:
        if row.expected is not None:
            card = row.cardinality
            buckets[card] += 1
            method_mix[row.method][card] += 1
            exact_mix[row.method][card] += int(row.exact())
            key = (row.project, row.site)
            at_site[key].add(card)
            typed_sites[row.kind].add(key)
            kind = row.kind + ("-" + row.method if row.kind == "unused" else "")
            kinds[(kind, row.exact())] += 1
            if any(target[0] != row.site[0] for target in row.expected):
                cross_files[key].append(row.exact())
            if card == 0:
                typed_zero[row.kind].add(key)
                typed_zero_pairs[row.kind] += 1
            if row.verified_unused:
                verified_unused.add(key)
        configs = defaultdict(set)
        for (session, mode, stage, status), count in row.observations.items():
            cfg = session + "/" + mode
            requests[stage] += count
            per_config[cfg] += count
            if status == "exact":
                exact[stage] += count
            else:
                errors[stage + "/" + status] += count
            if stage == "source":
                configs[cfg].add(status)
        for cfg, outcomes in configs.items():
            unique_in_config[cfg] += 1
            exact_in_config[cfg] += int(outcomes == {"exact"})
    return {
        "projects": len({i.project for i in items}),
        "crossFile": {"positions": len(cross_files), "exactPositions": sum(all(v) for v in cross_files.values()),
                      "pairs": sum(len(v) for v in cross_files.values()),
                      "exactPairs": sum(sum(v) for v in cross_files.values())},
        "byKind": {kind: [kinds[(kind, True)], kinds[(kind, True)] + kinds[(kind, False)]]
                   for kind in sorted({k for k, _ in kinds})},
        "files": len({(i.project, i.site[0]) for i in items}), "positions": len(at_site),
        "positivePositions": sum(bool(s - {0}) for s in at_site.values()),
        "zeroPositions": sum(0 in s for s in at_site.values()),
        "byPositionKind": {k: {"positions": len(typed_sites[k]), "zeroPositions": len(typed_zero[k]),
                               "zeroPairs": typed_zero_pairs[k]} for k in ("comment", "use", "inactive", "unused", "unspecified")},
        "verifiedUnusedPositions": len(verified_unused),
        "manyPositions": sum(2 in s for s in at_site.values()),
        "mixedPositions": sum(0 in s and len(s) > 1 for s in at_site.values()),
        "pairs": sum(buckets.values()), "exactPairs": sum(i.exact() is True for i in items),
        "editOnlyKeys": sum(i.expected is None for i in items),
        "positive": buckets[1] + buckets[2], "zero": buckets[0], "one": buckets[1], "many": buckets[2],
        "methods": sum(any(v) for v in method_mix.values()), "byMethod": method_mix,
        "exactByMethod": exact_mix,
        "cells": sum(n > 0 for vals in method_mix.values() for n in vals),
        "pairedOutcomes": sum(bool(zero and (one or many)) for zero, one, many in method_mix.values()),
        "sourceRepeats": requests["source"] - sum(buckets.values()),
        "stages": {s: [exact[s], requests[s]] for s in STAGES},
        "configurations": {k: {"pairs": unique_in_config[k], "exactPairs": exact_in_config[k],
                               "replies": per_config[k]} for k in sorted(per_config)},
        "observedFailures": dict(errors),
    }


def profile(items):
    groups = {scope: summarize([i for i in items if i.scope == scope]) for scope in ("real", "fixture")}
    core = [groups[group]["byMethod"][method][n] for group, method, n in CORE]
    exact = [groups[group]["exactByMethod"][method][n] for group, method, n in CORE]
    return {**groups, "core": core, "coreExact": exact, "coreCells": sum(n > 0 for n in core),
            "corePassed": sum(1 for n, p in zip(core, exact, strict=True) if n and n == p),
            "coreFloor": min(core)}


def result(ledger, environment, auxiliary, imports):
    cases = ledger.checked()
    names = sorted(ledger.languages, key=lambda k: ledger.languages[k].casefold())
    return {
        "format": 1, "server": environment["one"],
        "evidenceFormat": environment.get("format", "language-wave"),
        "contrastRequests": environment.get("contrastRequests", 0),
        "archiveSha256": environment["archives"], "additionalSha256": imports,
        "additionalResponses": dict(ledger.extra), "auxiliary": auxiliary,
        "core": CORE, "methods": METHODS, "languages": ledger.languages,
        "totals": {s: summarize([i for i in cases if i.scope == s]) for s in SCOPES},
        "build": {k: summarize([i for i in cases if i.language == k]) for k in BUILD},
        "profiles": {k: profile([i for i in cases if i.language == k]) for k in names},
        "cases": [i.export() for i in cases],
    }


def load_source(source):
    bench = source.resolve()
    if (bench / "bench").is_dir():
        bench /= "bench"
    require((bench / "navigation" / "contracts.py").is_file(), "expected a trusted One LSP source tree")
    # Keep bench/contracts.py ahead of the same-named file in navigation/.
    sys.path[:] = [str(bench)] + [s for s in sys.path if s != str(bench)]
    from navigation import contracts as c, record, repositories as repo, scoring, wave_report as wave
    for module in (c, record, repo, scoring, wave):
        require(Path(module.__file__).resolve().parent == bench / "navigation", "different source already loaded")
    require(tuple(c.METHODS) == METHODS and tuple(c.MODES) == MODES and tuple(c.SESSIONS) == SESSIONS,
            "different navigation contract")
    return bench, c, record, repo, scoring, wave


def verified_blobs(root, env, names):
    paths = {n: n + ".json.gz" for n in names}
    # Read exactly the bytes covered by the manifest. An uncompressed directory next to an
    # archive cannot silently replace the records used for scoring.
    payloads = {k: (root / v).read_bytes() for k, v in paths.items()}
    require({paths[k]: fingerprint(data) for k, data in payloads.items()} == env["archives"],
            "evidence digests differ")
    return {k: json.loads(gzip.decompress(data)) for k, data in payloads.items()}


def read_wave(source, extras=(), results=None, *, include_supplement=True):
    bench, c, record, repo, scoring, wave = load_source(source)
    root = results or bench / "results" / "language-wave"
    env = json.loads((root / "environment.json").read_bytes())
    server = env["one"]
    require(re.fullmatch(r"[A-Za-z0-9._+-]+", server["version"]) and
            re.fullmatch(r"[0-9a-f]{64}", server["sha256"]) and
            re.fullmatch(r"[0-9a-f]{64}", server["revision"]), "unexpected server identity")
    if __package__:
        from .archive_depth import (FORMAT, check_base_lifecycle, check_editors, sources,
                                    verify_conditions, verify_contrast)
    else:
        from archive_depth import (FORMAT, check_base_lifecycle, check_editors, sources,
                                   verify_conditions, verify_contrast)
    full = env.get("format") == FORMAT
    require(full or "format" not in env, "unknown evidence format")
    base_lifecycle = "base-lifecycle.json.gz" in env["archives"]
    require(full or not base_lifecycle, "unexpected base lifecycle evidence")
    settings = "conditionsRequests" in env
    require(not settings or (full and "contrastRequests" in env), "C settings without primary capture")
    if full:
        require(env["sources"] == sources(bench, contrast="contrastRequests" in env,
                                          conditions=settings, base_lifecycle=base_lifecycle),
                "recording source files changed")
    last = "supplement" if full else "probes"
    files = [*c.SESSIONS.values(), "projects", "editors", "lifecycle", last]
    if base_lifecycle:
        files.append("base-lifecycle")
    if settings:
        files.append("conditions")
    blobs = verified_blobs(root, env, files)
    if full and "contrastRequests" in env:
        require(verify_contrast(blobs["supplement"], server) == env["contrastRequests"],
                "contrast plan count differs")
    # Verify expected destinations against the source contracts and rescore all replies.
    fixtures = {kind: blobs[key] for kind, key in c.SESSIONS.items()}
    c.verify_sessions(fixtures, server)
    projects = blobs["projects"]
    wave.projects(projects, server)
    editors = blobs["editors"]
    life = blobs["lifecycle"]
    if full:
        check_editors(editors, server, wave)
    else:
        wave.editors(editors, server)
        wave.probes(blobs["probes"], server)
    wave.lifecycle(life, server)
    auxiliary = {
        "editors": {k: {s: [sum(v is True for v in row[k]["checks"].values()),
                                len(row[k]["checks"]), row[k]["editCycles"]]
                        for s, row in editors.items()} for k in sorted(editors["cycle"])},
        "lifecycle": {k: {r["mode"]: [r["verifiedRequests"], r["verifiedEmpty"], life["rounds"]]
                          for r in life["runs"] if r["language"] == k}
                      for k in sorted({r["language"] for r in life["runs"]})},
    }
    if base_lifecycle:
        profiles, stores = check_base_lifecycle(blobs["base-lifecycle"], server)
        require(not profiles.keys() & auxiliary["lifecycle"].keys(), "overlapping lifecycle rosters")
        auxiliary["lifecycle"].update(profiles)
        auxiliary["lifecycleSQLite"] = stores
        require(auxiliary["lifecycle"].keys() == auxiliary["editors"].keys(),
                "incomplete combined lifecycle roster")
    if settings:
        conditioned = verify_conditions(blobs["conditions"], server)
        require(env["conditionsRequests"] == conditioned["requests"], "C settings count differs")
        auxiliary["conditions"] = conditioned
    langs = {v["language"] for v in repo.REPOS.values()}
    names = {k: record.NAMES[k] for k in sorted(langs)}
    require(len(names) == 27, "expected the 27-language wave")
    db = Ledger(server["sha256"], names, scoring.compare)
    for mode, groups in projects.items():
        for key, run in groups.items():
            meta = repo.REPOS[key]
            for row in wave.file_numbers(key, run, decode=True)["rows"]:
                db.add({"scope": "real", "language": meta["language"], "project": meta["repo"],
                        "revision": meta["revision"], "site": row["site"], "method": row["method"],
                        "stage": "source" if row["stage"] == "original" else row["stage"],
                        "mode": mode, "session": "workspace", "expected": row["expected"],
                        "reply": row["reply"], "serverSha256": run["executableSha256"], "evidence": key})
    identities = {k: fingerprint(canonical(v.files)) for k, v in c.CASES.items()}
    require(len(set(identities.values())) == len(identities), "duplicate fixture source")
    for session, groups in fixtures.items():
        for path, run in groups.items():
            if path.endswith("/summary.json"):
                continue
            key = run["key"]
            for row in run["rows"]:
                scope, lang = origin(key, c.CASES[key].languages, row["site"])
                db.add({"scope": scope, "language": lang, "project": key, "revision": identities[key],
                        "site": row["site"], "method": row["method"],
                        "stage": "first" if run.get("first") is not None else row["stage"],
                        "mode": run["options"]["indexMode"], "session": session, "expected": row["expected"],
                        "reply": row["reply"], "serverSha256": run["executableSha256"], "evidence": key})
    digests = []
    if full and include_supplement:
        extra_records = blobs["supplement"]
        require(isinstance(extra_records, list), "expected an array of supplemental records")
        for row in extra_records:
            db.add(row, imported=True)
        if extra_records:
            digests.append(env["archives"]["supplement.json.gz"])
    for path in extras:
        data = path.read_bytes()
        digest = fingerprint(data)
        require(digest not in digests and data.strip(), "duplicate or empty supplement")
        digests.append(digest)
        for number, line in enumerate(data.splitlines(), 1):
            try:
                db.add(json.loads(line), imported=True)
            except (ValueError, TypeError, KeyError) as exc:
                raise ValueError(f"supplement {len(digests)} line {number} failed validation") from exc
    return result(db, env, auxiliary, sorted(digests))


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--source", required=True, type=Path, help="trusted One LSP source root or bench directory")
    cli.add_argument("--results", type=Path, help="override the language-wave archive directory")
    cli.add_argument("--extra", action="append", default=[], type=Path, help="normalized additional JSONL observations")
    cli.add_argument("--out", type=Path, default=Path.cwd())
    cli.add_argument("--check", action="store_true", help="verify outputs byte for byte without writing files")
    args = cli.parse_args()
    if __package__:
        from .depth_report import english, chinese
    else:
        from depth_report import english, chinese
    data = read_wave(args.source, args.extra, args.results)
    outputs = {"depth.json": canonical(data) + b"\n", "REPORT.md": english(data).encode(),
               "depth.zh-CN.html": chinese(data).encode()}
    if not args.check:
        args.out.mkdir(parents=True, exist_ok=True)
    for name, raw in outputs.items():
        path = args.out / name
        if args.check:
            require(path.read_bytes() == raw, f"generated output differs: {name}")
        else:
            path.write_bytes(raw)
    for scope, s in data["totals"].items():
        print(scope, s["projects"], "inputs,", s["positions"], "positions,", s["exactPairs"], "/", s["pairs"], "exact")


if __name__ == "__main__":
    main()
