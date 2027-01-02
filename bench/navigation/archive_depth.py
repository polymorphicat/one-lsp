"""Package the original runner outputs, then verify the portable archive before publication."""
import argparse
from collections import Counter
from hashlib import sha256
import gzip
import json
import math
import os
from pathlib import Path
import re
from tempfile import TemporaryDirectory

if __package__:
    from .depth import canonical, fingerprint, load_source, position, read_wave, require
else:
    from depth import canonical, fingerprint, load_source, position, read_wave, require

FORMAT = "navigation-depth-v1"
EDITORS = ("cycle", "distinct")


def sources(bench, *, contrast=False, conditions=False, base_lifecycle=False):
    names = ["contracts.py", "preview_contracts.py", "projects.py", "projects.lock.json",
             "navigation/sites.json", "navigation/repositories.lock.json",
             "navigation/cases.py", "navigation/supplement.py", "navigation/boundaries.py",
             "navigation/swift.py", "navigation/haskell.py", "navigation/contracts.py",
             "navigation/sources.py", "navigation/scoring.py", "navigation/replay.py",
             "navigation/repositories.py", "navigation/workspaces.py", "navigation/verify_lifecycle.py",
             "navigation/wave_report.py", "navigation/record.py", "accuracy/probes.py",
             "accuracy/verification.py", "prepare.py", "performance/transport.py"]
    if base_lifecycle:
        names.append("navigation/verify_base_lifecycle.py")
    if contrast:
        names.extend(("navigation/contrast.py", "navigation/contrast.json"))
    if conditions:
        names.append("navigation/conditions.py")
    paths = [bench / name for name in names]
    paths += [bench.parent / "integration" / "benchmark" / name
              for name in ("fixtures.py", "semantic_memory.py", "bench.py", "features.py", "large.py")]
    return {p.relative_to(bench.parent).as_posix(): fingerprint(p.read_bytes()) for p in paths}


def editor_inputs():
    import contracts as editor
    from preview_contracts import PREVIEWS
    standard, additional = set(editor.CASES), set(PREVIEWS)
    require(len(standard) == 17 and len(additional) == 10 and not standard & additional
            and len(editor.CHECKS) == 25, "changed editor roster")
    return standard, additional


def check_editors(rows, server, wave):
    import contracts as editor
    base, additional = editor_inputs()
    require(set(rows) == set(EDITORS), "missing editor schedule")
    more = {}
    for schedule, entries in rows.items():
        require(set(entries) == base | additional, "incomplete editor results")
        distinct = schedule == "distinct"
        more[schedule] = {k: row for k, row in entries.items() if k in additional}
        for key, row in entries.items():
            required = {"checks", "diagnostics", "editCycles", "language", "peakProcesses",
                        "peakRssMiB", "samples", "sha256", "wrongTargets"}
            if key in additional or distinct:
                required.add("distinctEdits")
            if key in additional:
                required.update(("passed", "failed", "unavailable", "navigationTarget", "completionTarget",
                                 "expectedRenameSites", "diagnosticMode", "spacing"))
            require(set(row) == required, "changed editor record shape")
            require(row["language"] == key and row["sha256"] == server["sha256"]
                    and row.get("distinctEdits", False) is distinct and row["editCycles"] == 120,
                    "nonmatching editor identity")
            checks = row["checks"]
            require(set(checks) == set(editor.CHECKS) and all(flag is True for flag in checks.values()),
                    "missing or failed editor check")
            require(type(row["peakProcesses"]) is int and row["peakProcesses"] == 1
                    and type(row["wrongTargets"]) is int and row["wrongTargets"] == 0
                    and math.isfinite(row["peakRssMiB"]) and row["peakRssMiB"] > 0, "invalid process summary")
            negative = row["diagnostics"]
            expect_syntax = key in editor.SYNTAX or key in additional
            require(isinstance(negative, list) and negative and
                    all(isinstance(v, str) and re.fullmatch(r"[A-Za-z0-9._-]{1,80}", v) for v in negative)
                    and any((v == "syntax") == expect_syntax for v in negative), "missing diagnostic observation")
            samples = row["samples"]
            require([s["iteration"] for s in samples] == [1, *range(4, 121, 4)],
                    "incomplete editor memory trace")
            fields = {"iteration", "files", "index", "rss", "live", "gc"}
            if distinct:
                fields.add("rustHeap")
            require(all(set(s) == fields and all(type(v) is int and v >= 0 for v in s.values())
                        and s["files"] and s["rss"] for s in samples) and editor.stable_index(samples),
                    "invalid editor memory or index trace")
    wave.editors(more, server)


def check_base_lifecycle(data, server):
    """Rebuild the two-file oracle and check the original engines' separate capture."""
    from navigation.verify_base_lifecycle import BaseBinding, CASES
    from navigation.verify_lifecycle import Failure, LANGUAGES, MIB, MODES, check_memory

    require(set(CASES) == editor_inputs()[0] and not set(CASES).intersection(LANGUAGES),
            "changed base lifecycle roster")
    settings = {"passed": True, "system": "Linux", "machine": "x86_64", "python": "3.12.14",
                "rounds": 24, "maxRssGrowthMiB": 32, "caseTimeoutSeconds": 90,
                "executableSha256": server["sha256"]}
    require("runs" in data and isinstance(data["runs"], list) and
            canonical({k: v for k, v in data.items() if k != "runs"}) == canonical(settings),
            "base lifecycle identity or settings changed")
    projects = {k: BaseBinding(k).project for k in CASES}
    pending = {(k, m) for k in projects for m in MODES}
    for run in data["runs"]:
        key = run["language"], run["mode"]
        require(key in pending, "unexpected or duplicate base lifecycle run")
        pending.remove(key)
        project = projects[key[0]]
        n = len(project.files)
        expected = {"language": key[0], "mode": key[1], "version": server["version"],
                    "stage": "passed", "caseSha256": project.digest, "cleanExits": 3,
                    "verifiedRequests": 128, "verifiedEmpty": 28,
                    "sqlite": {"quickCheck": True, "records": n + 2}}
        require(canonical({k: v for k, v in run.items() if k not in ("memory", "checkpoints")})
                == canonical(expected), "base lifecycle check or SQLite inspection changed")
        counters = dict(cold=(0, n, n), warm=(n, 0, 0), dirty=(n, 0, 0), discarded=(n + 2, 0, 0),
                        saved=(n + 2, 0, 1), isolated=(0, n, n), restart=(n - 1, 1, 1),
                        watched=(n, 1, 1), unchanged=(n, 1, 1), restored=(n + 1, 1, 1))
        require(run["checkpoints"].keys() == counters.keys(), "missing base cache checkpoint")
        for stage, row in run["checkpoints"].items():
            require(set(row) == {"hits", "misses", "writes", "diskBytes", "rssBytes", "indexBytes"}
                    and all(type(v) is int for v in row.values())
                    and (row["hits"], row["misses"], row["writes"]) == counters[stage]
                    and min(row["diskBytes"], row["rssBytes"], row["indexBytes"]) > 0,
                    "base cache checkpoint differs")
        memory = run["memory"]
        samples = memory["samples"]
        require(isinstance(samples, list) and len(samples) == data["rounds"] and
                all(isinstance(pair, list) and len(pair) == 2 and
                    all(set(s) == {"rssBytes", "indexBytes"} and
                        all(type(v) is int and v > 0 for v in s.values()) for s in pair) for pair in samples),
                "incomplete base memory samples")
        try:
            summary = check_memory(samples, data["maxRssGrowthMiB"] * MIB)
        except Failure as exc:
            raise ValueError("base lifecycle memory limit exceeded") from exc
        require(memory == {"samples": samples, **summary}, "base memory summaries changed")
    require(not pending, "missing base lifecycle run")
    profiles, stores = {}, {}
    for run in data["runs"]:
        language, mode = run["language"], run["mode"]
        profiles.setdefault(language, {})[mode] = [
            run["verifiedRequests"], run["verifiedEmpty"], data["rounds"]]
        stores.setdefault(language, {})[mode] = run["sqlite"]["records"]
    return profiles, stores


def raw_editors(qa, tag):
    base, additional = editor_inputs()
    records = {name: {} for name in EDITORS}
    for group, roster in (("existing", base), ("edits", additional)):
        directory = qa / f"{tag}-{group}"
        for key in sorted(roster):
            records["cycle"][key] = json.loads((directory / (key + ".json")).read_bytes())
            with gzip.open(directory / (key + ".json.gz"), "rb") as f:
                records["distinct"][key] = json.load(f)
    return records


def public_reply(row):
    # Keep every field needed for scoring, but no arbitrary error text.
    reply = row["reply"]
    if "error" in reply:
        reply["error"] = True
        reply.pop("code", None)
    for site in reply.get("locations", []):
        position(site)
    return row


def read_extras(paths):
    rows = []
    seen = set()
    for path in paths:
        data = path.read_bytes()
        digest = fingerprint(data)
        require(digest not in seen and data.strip(), "empty or repeated supplemental input")
        seen.add(digest)
        for line in data.splitlines():
            rows.append(public_reply(json.loads(line)))
    return rows


def read_contrast(directories):
    """Read split or combined captures. Every row must match its containing file."""
    result = []
    for directory in directories:
        files = sorted(directory.glob("*/*.jsonl"))
        require(files, "empty contrast capture directory")
        for path in files:
            rows = read_extras([path])
            require(all(row["mode"] == path.parent.name and
                        row["evidence"] == "contrast-" + path.stem for row in rows),
                    "contrast records do not match their file")
            result.extend(rows)
    return result


def verify_contrast(rows, server):
    """Validate the full two-mode plan independently of response order or verdict."""
    from navigation import contrast
    expected = Counter()
    require(set(contrast.CASES) == set(contrast.REPOS) and len(contrast.CASES) == 27,
            "incomplete contrast project roster")
    for key, cases in contrast.CASES.items():
        contrast.validate(key, cases)
        require({"use", "comment"} <= {entry["kind"] for entry in cases},
                "missing cross-file use or comment control")
        for mode in contrast.MODES:
            for plan in contrast.expectations(key, mode, server["sha256"], cases):
                if key == "c" and plan["kind"] == "unused":
                    require(plan.get("fallbackFlags") == ["-UCURL_DISABLE_HTTP"],
                            "HTTP declaration control requires an explicitly active branch")
                else:
                    require("fallbackFlags" not in plan, "unexpected contrast flags")
                expected[canonical(plan)] += 1
    recorded = Counter(canonical({key: value for key, value in row.items() if key != "reply"})
                       for row in rows if row["evidence"].startswith("contrast-"))
    require(recorded == expected and all(n == 1 for n in recorded.values()),
            "missing, repeated or changed contrast requests or expectations")
    return sum(recorded.values())


def verify_conditions(rows, server):
    """Independently reconstruct both curl sites under all three flag settings."""
    from navigation import conditions, contrast, scoring
    flags = {
        "disabled": ["-UHAVE_GSSAPI", "-UCURL_DISABLE_FTP", "-UCURL_DISABLE_HTTP"],
        "enabled": ["-DHAVE_GSSAPI=1", "-UCURL_DISABLE_FTP"],
        "ftp-disabled": ["-DHAVE_GSSAPI=1", "-DCURL_DISABLE_FTP=0", "-DCURL_DISABLE_HTTP=0"],
    }
    require(conditions.CONFIGS == flags and isinstance(rows, list) and len(rows) == 30,
            "changed C configurations or incomplete capture")
    inactive, = (c for c in contrast.CASES["c"] if c["kind"] == "inactive")
    field, = (c for c in contrast.CASES["c"] if c["kind"] == "unused"
              and c["symbol"] == "trailers_bytes_sent")
    target, = (s for s in contrast.SITES["c"] if s["symbol"] == inactive["symbol"])
    methods = {"caller": ("definition", "declaration", "implementation"),
               "field": ("definition", "references")}
    indexed = {}
    for row in rows:
        key = (row["configuration"], row["mode"], position(row["site"]), row["method"])
        require(key not in indexed, "duplicate C request")
        indexed[key] = row
    configs = []
    for label, options in flags.items():
        active = label == "enabled"
        http = {"disabled": "active", "enabled": "unknown", "ftp-disabled": "inactive"}[label]
        cases = {
            "caller": {**target, "kind": "use", "site": inactive["site"]} if active else inactive,
            "field": field if http == "active" else {**field, "kind": http, "definition": []},
        }
        contrast.validate("c", list(cases.values()), conditional=True)
        require(conditions.plan(label) == list(cases.values()) and
                all(tuple(contrast.operations(cases[k])) == methods[k] for k in cases),
                "changed conditional-compilation plan")
        statuses = {}
        for mode in ("onDemand", "preload"):
            statuses[mode] = {}
            for purpose, case in cases.items():
                scores = {}
                for plan in contrast.expectations("c", mode, server["sha256"], [case],
                                                  settings={"fallbackFlags": options}):
                    method = plan["method"]
                    row = indexed.get((label, mode, position(case["site"]), method))
                    require(row is not None and set(row) == set(plan) | {"configuration", "verdict", "reply"},
                            "missing or unknown C record")
                    require(canonical({k: row[k] for k in plan}) == canonical(plan)
                            and row["fallbackFlags"] == options, "changed C flags or expected request")
                    reply = row["reply"]
                    require(isinstance(reply, dict) and set(reply) <= {
                        "locations", "duplicates", "malformed", "external", "error", "unsupported"}
                        and ("locations" in reply or "error" in reply or reply.get("unsupported"))
                        and isinstance(reply.get("unsupported", False), bool), "unknown C reply")
                    for site in reply.get("locations", []):
                        position(site)
                    status = scoring.compare(plan["expected"], reply)["status"]
                    require(status == row["verdict"], "recorded C verdict does not match reply")
                    scores[method] = status
                statuses[mode][purpose] = scores
        configs.append({"configuration": label, "fallbackFlags": options, "active": active, "http": http,
                        "expected": {k: {m: case[m] for m in methods[k]} for k, case in cases.items()},
                        "status": statuses})
    project = contrast.REPOS["c"]
    return {"site": inactive["site"], "symbol": inactive["symbol"], "project": project["repo"],
            "fieldSite": field["site"], "fieldSymbol": field["symbol"],
            "revision": project["revision"], "configurations": configs, "requests": len(rows),
            "exact": sum(row["verdict"] == "exact" for row in rows)}


def raw(bench_modules, qa, tag, extra, contrast, conditions=None):
    bench, c, _, repo, _, wave = bench_modules
    root = qa / "results" / tag
    blobs = {folder: c.records(root / folder) for folder in c.SESSIONS.values()}
    project_rows = {}
    for mode in c.MODES:
        project_rows[mode] = {}
        for key in repo.REPOS:
            run = json.loads((root / "projects" / mode / (key + ".json")).read_bytes())
            project_rows[mode][key] = wave.file_numbers(key, run, decode=False)
    blobs["projects"] = project_rows
    blobs["editors"] = raw_editors(qa, tag)
    blobs["lifecycle"] = json.loads((qa / f"{tag}-life.json").read_bytes())
    base_path = qa / f"{tag}-base-life.json"
    if base_path.exists():
        blobs["base-lifecycle"] = json.loads(base_path.read_bytes())
    blobs["supplement"] = sorted(read_extras(extra) + read_contrast(contrast), key=canonical)
    if conditions is not None:
        require(contrast, "C settings require a paired default contrast capture")
        rows = json.loads(conditions.read_bytes())
        require(isinstance(rows, list), "expected a C settings array")
        blobs["conditions"] = sorted((public_reply(r) for r in rows), key=canonical)
    return blobs


def write(bench, output, blobs, server, *, contrast=False):
    output.mkdir(parents=True, exist_ok=True)
    environment = {"format": FORMAT, "one": server, "archives": {},
                   "sources": sources(bench, contrast=contrast, conditions="conditions" in blobs,
                                      base_lifecycle="base-lifecycle" in blobs)}
    if "conditions" in blobs:
        environment["conditionsRequests"] = verify_conditions(blobs["conditions"], server)["requests"]
    if contrast:
        environment["contrastRequests"] = verify_contrast(blobs["supplement"], server)
    for name, blob in sorted(blobs.items()):
        text = canonical(blob)
        require(not re.search(rb'file://|/(?:home|Users|workspace/scratch|tmp|dev/shm|mnt/data)/', text),
                "record contains a local path")
        key = name + ".json.gz"
        packed = gzip.compress(text, compresslevel=6, mtime=0)
        environment["archives"][key] = sha256(packed).hexdigest()
        (output / key).write_bytes(packed)
    (output / "environment.json").write_text(
        json.dumps(environment, indent=2, sort_keys=True) + "\n", encoding="utf-8")


def publish(source, qa, tag, server, out, extra, contrast=(), conditions=None, *, require_base_life=False):
    require(re.fullmatch(r"[A-Za-z0-9_-]+", tag), "invalid tag")
    require(not out.exists(), "refusing to replace an existing evidence directory")
    require(not require_base_life or (qa / f"{tag}-base-life.json").is_file(), "missing TAG-base-life.json")
    out.parent.mkdir(parents=True, exist_ok=True)
    modules = load_source(source)
    with TemporaryDirectory(prefix=".stage-", dir=out.parent) as draft:
        root = Path(draft) / "evidence"
        blobs = raw(modules, qa, tag, extra, contrast, conditions)
        require(not require_base_life or "base-lifecycle" in blobs, "missing TAG-base-life.json")
        write(modules[0], root, blobs, server, contrast=bool(contrast))
        report = read_wave(source, results=root)
        os.rename(root, out)
    return report


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--source", type=Path, required=True)
    cli.add_argument("--qa", type=Path, required=True)
    cli.add_argument("--tag", required=True)
    cli.add_argument("--version", required=True)
    cli.add_argument("--revision", required=True)
    cli.add_argument("--sha256", help="executable hash, defaults to the contents of QA/sha")
    cli.add_argument("--out", type=Path, required=True)
    cli.add_argument("--extra", action="append", type=Path, default=[])
    cli.add_argument("--contrast", action="append", type=Path, default=[],
                     help="one or more captures of the complete contrast plan, combined or split by kind")
    cli.add_argument("--conditions", type=Path, help="separate C settings capture from conditions.py")
    cli.add_argument("--require-base-life", action="store_true",
                     help="require the separate QA/TAG-base-life.json run for the original 17 languages")
    a = cli.parse_args()
    server = {"version": a.version, "revision": a.revision,
              "sha256": a.sha256 or (a.qa / "sha").read_text(encoding="ascii").strip()}
    data = publish(a.source, a.qa, a.tag, server, a.out, a.extra, a.contrast, a.conditions,
                   require_base_life=a.require_base_life)
    print(len(data["profiles"]), "languages,", len(data["auxiliary"]["editors"]),
          "editor profiles,", len(data["auxiliary"]["lifecycle"]), "lifecycle profiles,",
          sum(data["additionalResponses"].values()), "supplementary replies")


if __name__ == "__main__":
    main()
