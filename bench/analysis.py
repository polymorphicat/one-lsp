"""Validate identities, summarize the paired runs, and recompute agreement offline."""
import gzip
import hashlib
import json
from pathlib import Path
import statistics

from accuracy.go_bindings import verified as verify_go_bindings
from accuracy.score import summarize
from accuracy.verification import (assess, assess_outline, check_routes, compare_search, edit_targets, exact, reference_probes,
                                   review_probes, roundtrip_probes, safe, search_queries, shifted_starts, strict_module_paths)
from contracts import CASES, CHECKS, stable_index
from performance.metrics import METHODS, operations
from navigation.contracts import session_records, verify_sessions
from navigation.alternatives import RECEIVERS, verified as verified_alternatives
from navigation.repositories import verified as verified_workspaces
from suite import ALL, GROUPS, HERE, PROJECTS
from supplement import service_lifetime, supplemental

NAMES = {"go": "Go", "ts": "TypeScript", "rs": "Rust", "py": "Python", "zig": "Zig", "lua": "Lua", "dart": "Dart", "gvy": "Groovy"}
GROUP_NAMES = [*ALL, *["mixed-" + "-".join(ids) for ids in GROUPS]]
SIDES = ["one", "native"]
CACHES = ["cold", "warm"]


def read(path):
    data = path.read_bytes()
    return json.loads(gzip.decompress(data) if path.suffix == ".gz" else data)


def require(value, message):
    if not value:
        raise ValueError(message)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def center(values):
    if any(item is None for item in values):
        return None
    return round(statistics.median(values), 3)


def check_binary(meta, server):
    require(server["sha256"] == meta["one"]["sha256"] and server["version"] == meta["one"]["version"],
            "results from different One LSP binaries")


def agreement(base, meta, key, sample="plans"):
    path = HERE / "accuracy" / sample / f"{key}.json"
    plan = read(path)
    require(plan["revision"] == PROJECTS[key]["revision"] and plan["repo"] == PROJECTS[key]["repo"],
            f"{key}: changed project")
    require(plan["seed"] == {"plans": 20261231, "second": 20270101}[sample], f"{key}: changed sampling seed")
    queries = plan["queries"]
    require(len(queries) == plan["requested"] == 100, f"{key}: expected 100 queries")
    targets = {(q["definition"]["path"], q["definition"]["line"], q["definition"]["character"]) for q in queries}
    require(len(targets) == len(queries) and all(q["path"] != q["definition"]["path"] for q in queries),
            f"{key}: expected distinct cross-file targets")
    control, candidate = [read(base / "raw" / f"{key}-{s}.json.gz") for s in ("native", "one")]
    require(digest(path.read_bytes()) == control["planSha256"], f"{key}: stale queries")
    check_binary(meta, candidate["server"])
    require(control["server"]["version"] == meta["tools"]["native"][key], f"{key}: unexpected native version")
    summary = summarize(plan, control, candidate)
    require(read(base / "summary" / f"{key}.json") == summary, f"{key}: inconsistent agreement summary")
    audit = read(base / "reverse" / f"{key}.json.gz")
    require(audit["one"] == summary["one"] and audit["server"]["version"] == summary["native"]["version"],
            f"{key}: stale reverse lookup binaries")
    require(all(summary[k] == audit[k] for k in ("sourceSha256", "planSha256")),
            f"{key}: different reverse lookup inputs")
    probes = reference_probes(queries, control["replies"], candidate["replies"])
    refs = summary["references"]
    require(len(probes) == refs["returned"] - refs["matched"], f"{key}: incorrect reference count")
    reverse = review_probes(probes, audit["replies"])
    require(reverse == read(base / "reverse" / f"{key}.json"), f"{key}: inconsistent reverse lookup summary")
    summary["reverse"] = reverse
    back = read(base / "reverse-one" / f"{key}.json.gz")
    verify_source(back, meta, summary)
    require(back["one"] == summary["one"], f"{key}: inconsistent candidate metadata")
    self_check = review_probes(probes, back["replies"])
    require(self_check == read(base / "reverse-one" / f"{key}.json")
            and self_check["confirmed"] == self_check["total"],
            f"{key}: One LSP could not resolve a reported reference")
    summary["reverseOne"] = self_check
    if key == "dart":
        summary["shiftedStarts"] = shifted_starts(control["replies"], candidate["replies"])
    if key == "gvy":
        all_refs = roundtrip_probes(queries, candidate["replies"])
        summary["roundtrip"] = {}
        for side in SIDES:
            folder = base / ("roundtrip-" + side)
            extra = read(folder / f"{key}.json.gz")
            require(extra["one"] == summary["one"] and extra["server"]["version"] == summary[side]["version"]
                    and all(extra[k] == summary[k] for k in ("planSha256", "sourceSha256")),
                    f"{key}: {side} mismatched round-trip inputs")
            stats = review_probes(all_refs, extra["replies"])
            require(stats == read(folder / f"{key}.json"), "inconsistent round-trip results")
            if side == "one":
                check_binary(meta, extra["server"])
                require(stats["total"] == stats["confirmed"], "inconsistent One LSP reference")
            summary["roundtrip"][side] = stats
    external = []
    if key == "lua":
        scoped = read(base / "lua-path/raw/lua-native.json.gz")
        config = HERE / "accuracy/config/luals-path.json"
        require(scoped["profile"] == "strict-lua-path" and scoped["configSha256"] == digest(config.read_bytes())
                and scoped["server"] == control["server"], "LuaLS module profile changed")
        summary["strictPath"] = summarize(plan, scoped, candidate)["definition"]
        external = strict_module_paths(queries, scoped["replies"])
        # Fix the number of reviewed differences for this source and query lock.
        # Any new abstention must fail, even if a native request also went empty.
        evidence = scoped["evidence"]
        require(len(evidence) == len(external) == 1, "unexpected Lua module differences")
        for i, proof in zip(external, evidence, strict=True):
            target = queries[i]["definition"]["path"]
            require(proof["target"] == target and proof["mappedName"] != proof["literal"]
                    and proof["mappedName"].replace(".", "/") + ".lua" == target
                    and target not in proof["checkedPaths"], "invalid Lua package mapping")
        summary["moduleEvidence"] = evidence
    for i, (q, row) in enumerate(zip(queries, candidate["replies"], strict=True)):
        target = None if i in external else q["definition"]
        require(exact(row["definition"], target), f"{key}: missed or incorrect target {i}")
    summary["externalModules"] = external
    summary["externalQueries"] = [queries[i] for i in external]
    if sample == "second":
        return summary
    summary["memory"] = {}
    for side in SIDES:
        data = read(base / "memory" / f"{key}-{side}.json")
        require(data["server"] == summary[side] and data["planSha256"] == summary["planSha256"],
                f"{key}: mismatched accuracy memory")
        points = data.pop("memory")
        validate_memory(data, points, 1, f"{key} {side}")
        summary["memory"][side] = data
    return summary


def verify_source(raw, meta, accuracy):
    check_binary(meta, raw["server"])
    require(all(raw[k] == accuracy[k] for k in ("sourceSha256", "planSha256")), "different query inputs")


def verification(base, meta, key, accuracy, sample="plans"):
    plan = read(HERE / "accuracy" / sample / f"{key}.json")
    edited = edit_targets(plan, accuracy["planSha256"])
    verified = {}
    used = {q["path"] for q in plan["queries"]} | {q["definition"]["path"] for q in plan["queries"]}
    for mode in ("close", "retain"):
        folder = base / "strict" / mode
        raw = read(folder / "raw" / f"{key}.json.gz")
        verify_source(raw, meta, accuracy)
        require((raw["anchor"] is not None) == (mode == "retain") and raw["anchor"] not in used,
                f"{key}: invalid session anchor")
        summary = assess(plan["queries"], raw["replies"], edited)
        require(summary == read(folder / "summary" / f"{key}.json"), f"{key}: edited safety summary")
        require(safe(summary), f"{key}: incorrect or unstable answers in {mode}")
        verified[mode] = {**summary, "routing": check_routes(
            plan["queries"], raw["replies"], accuracy["externalModules"], edited)}
    require(verified["close"] == verified["retain"], f"{key}: coverage differs between sessions")
    audit = read(base / "search" / f"{key}.json")
    verify_source(audit, meta, accuracy)
    names = search_queries(plan)
    compare_search(names, audit["onDemand"], audit["preload"])
    verified["equalSearches"] = len(names)
    folder = base / "outline"
    raw = read(folder / "raw" / f"{key}.json.gz")
    verify_source(raw, meta, accuracy)
    outline = assess_outline(plan["queries"], raw["replies"])
    require(outline == read(folder / "summary" / f"{key}.json"), f"{key}: invalid outline score")
    require(not outline["failed"], f"{key}: missing, wrong or stale declaration ranges")
    verified["outlines"] = outline
    return verified


def checked_contract(path, meta, lang, cycles):
    data = read(path)
    require(data["language"] == lang and data["sha256"] == meta["one"]["sha256"], f"{lang}: stale contract")
    require(data["editCycles"] == cycles and set(data["checks"]) == CHECKS, f"{lang}: incomplete contract")
    require(all(v is True for v in data["checks"].values()) and data["wrongTargets"] == 0 and
            data["peakProcesses"] == 1, f"{lang}: failed checks")
    samples = data["samples"]
    require([s["iteration"] for s in samples] == [1, *range(4, cycles + 1, 4)]
            and stable_index(samples), f"{lang}: inconsistent memory samples")
    require(all(isinstance(s["rss"], int) and s["rss"] > 0 for s in samples), f"{lang}: missing RSS")
    data["peakRssMiB"] = max(data["peakRssMiB"], round(max(s["rss"] for s in samples) / 2**20, 2))
    return data


def functional(base, meta, lang):
    data = checked_contract(base / f"{lang}.json", meta, lang, 120)
    require(not data.get("distinctEdits"), f"{lang}: expected repeating text")
    return {k: data[k] for k in ("checks", "editCycles", "peakRssMiB", "diagnostics", "peakProcesses")}


def soak(base, meta, lang, rounds=12000):
    data = checked_contract(base / f"{lang}.json.gz", meta, lang, rounds)
    width = rounds // 10
    require(data.get("distinctEdits") is True, f"{lang}: expected distinct revisions")
    samples = data["samples"]
    require(all(a["gc"] <= b["gc"] for a, b in zip(samples, samples[1:])), f"{lang}: GC counter decreased")

    def window(end):
        chunk = [s for s in samples if end - width < s["iteration"] <= end]
        return {k: round(statistics.median(s[k] for s in chunk) / 2**20, 3)
                for k in ("rss", "live", "rustHeap")}

    return {"edits": data["editCycles"], "peakRssMiB": data["peakRssMiB"],
            "early": window(3 * width), "middle": window(13 * width // 2), "late": window(rounds),
            "previous": window(rounds - width),
            "cycles": samples[-1]["gc"] - samples[0]["gc"]}


def validate_memory(row, points, roots, label):
    require(points and row["samples"] == len(points), f"{label}: no process samples")
    require(row["peakRssMiB"] == max(p["rssMiB"] for p in points), f"{label}: inconsistent peak")
    require(row["peakProcesses"] == max(p["processes"] for p in points), f"{label}: inconsistent process count")
    start, end = row["steadyWindowMs"]
    window = [p["rssMiB"] for p in points if start <= p["atMs"] < end and p["roots"] == roots]
    require(window and center(window) == row["steadyRssMiB"], f"{label}: invalid steady window")
    require(len(window) == row["steadySamples"], f"{label}: inconsistent steady sample count")


def check_jump(event, plan, accuracy, side, label):
    """Validate every jump, including absence, against a frozen target.

    Early readiness probes may return empty while indexing. A timed request
    for a supported definition may not succeed by abstaining.
    """
    if event["method"] not in ("first", "definition"):
        return
    project = event["project"]
    query = plan["queries"][project][event["index"]]
    target = query["definition"]
    status = event["status"]
    if status == "empty":
        require(event.get("results") == 0 and exact({"locations": [], **event}),
                f"{label}: nonempty or malformed reply marked empty")
    if status in ("valid", "miss"):
        require(event.get("results") == len(event["locations"]), f"{label}: wrong location count")
        correct = exact(event, target)
        require(correct == (status == "valid"), f"{label}: unchecked or ambiguous jump")
    if side != "one":
        return
    reviewed = accuracy[project]["externalQueries"]
    # Identify a specific reviewed package resolution, never every query
    # into the same source file. Confirmed external modules must stay empty.
    external = query in reviewed
    if event["method"] == "first" and status == "empty":
        return
    require(status == ("empty" if external else "valid"),
            f"{label}: unexpected jump response in {project} at {query['path']}:{query['line'] + 1}: {status}")


def validate_trace(row, data, meta, accuracy, group, key, cache):
    label = f"{group} {key} {cache}"
    require(row == data["summary"], f"{label}: raw and summary disagree")
    require((row["group"], row["side"], row["cache"]) == (group, key, cache), f"{label}: unexpected run")
    require(not row["failure"], f"{label}: failed run, see raw event log")
    plan = data["plan"]
    require(digest(json.dumps(plan, sort_keys=True).encode()) == row["planSha256"], f"{label}: plan changed")
    require(row["inputs"] == plan["inputs"] and
            list(plan["inputs"]) == row["projects"] == group.removeprefix("mixed-").split("-"),
            f"{label}: unexpected projects")
    for name, source in row["inputs"].items():
        require(all(accuracy[name][k] == v for k, v in source.items()), f"{label}: stale input")
    if key == "one":
        check_binary(meta, row["servers"]["one"])
    else:
        for name in row["projects"]:
            require(row["servers"][name]["version"] == meta["tools"]["native"][name],
                    f"{label}: unexpected native version")
    settings = row["settings"]
    require([settings[k] for k in ("files", "edits", "requests", "concurrency")] == [20, 50, 100, 8],
            f"{label}: nonstandard workload")
    require(row["openFiles"] == len(set(map(tuple, plan["files"]))) == 20, f"{label}: incomplete open set")
    require(row["operations"] == operations(data["events"]), f"{label}: invalid operation summary")
    for method in METHODS:
        expected = settings["edits" if method == "edit" else "requests"]
        require(row["operations"][method]["n"] == expected, f"{label}: incomplete {method} sequence")
    validate_memory(row, data["memory"], len(row["servers"]), label)
    barriers = [e["project"] for e in data["events"] if e["method"] == "openBarrier"]
    require(sorted(barriers) == sorted(row["projects"]), f"{label}: missing opening probe")
    for event in data["events"]:
        check_jump(event, plan, accuracy, key, label)
    origin = min(x["atMs"] for x in data["initialize"].values())
    ready = []
    for project in row["projects"]:
        matched = [e for e in data["events"] if e["method"] == "first" and
                   e["project"] == project and e["status"] == "valid"]
        ttfr = row["ttfrByProjectMs"][project]
        require(bool(matched) == (ttfr is not None), f"{label}: TTFR without hit")
        if key == "one":
            require(matched, f"{label}: One LSP did not reach a verified target")
        if matched:
            end = matched[0]["atMs"] + matched[0]["ms"]
            require(abs(end - data["initialize"][project]["atMs"] - ttfr) <= 0.003,
                    f"{label}: project TTFR inconsistent with event time")
            ready.append(end - origin)
    if row["ttfrMs"] is not None:
        require(ready and abs(max(ready) - row["ttfrMs"]) <= 0.004,
                f"{label}: combined TTFR inconsistent with event time")
    require(all(x is not None for x in row["ttfrByProjectMs"].values()) == (row["ttfrMs"] is not None),
            f"{label}: group TTFR is missing or incomplete")


def aggregate(runs):
    summaries = [r["summary"] for r in runs]
    result = {k: center([r[k] for r in summaries]) for k in ("ttfrMs", "peakRssMiB", "steadyRssMiB")}
    for k in ("settings", "planSha256"):
        require(all(s[k] == summaries[0][k] for s in summaries), f"mismatched {k}")
    result.update({
        "maxRssMiB": max(r["peakRssMiB"] for r in summaries),
        "peakProcesses": max(r["peakProcesses"] for r in summaries),
        "ttfrTrials": [r["ttfrMs"] for r in summaries],
        "planSha256": summaries[0]["planSha256"],
        "settings": summaries[0]["settings"],
        "queries": {key: len(queries) for key, queries in runs[0]["plan"]["queries"].items()},
        "operations": operations([event for run in runs for event in run["events"]]),
    })
    return result


def distinct_sites(first, second):
    def at(location):
        return location["path"], location["line"], location["character"]

    queries = [*first, *second]
    return {"queries": len(queries), "callers": len({at(x) for x in queries}),
            "targets": len({at(x["definition"]) for x in queries})}


def second_sample(base, meta):
    result = {}
    for key in ALL:
        plans = HERE / "accuracy"
        inputs = [read(plans / sample / f"{key}.json")["queries"] for sample in ("plans", "second")]
        scores = agreement(base / "accuracy", meta, key, "second")
        result[key] = {"counts": distinct_sites(*inputs), "accuracy": scores,
                       "strict": verification(base, meta, key, scores, "second")}
    return result


def source_only(base, server):
    folder = base / "zig-source"
    if not folder.exists():
        return None
    from accuracy.zig_source import verified
    return verified(folder, server)


def checked_search_rows(rows, queries, label):
    require(len(rows) == len(queries) == 100, f"{label}: incomplete workspace queries")
    targets = set()
    for row, query in zip(rows, queries, strict=True):
        target = query["definition"]
        # Older samples put a TypeScript cursor after a leading dollar.
        # The performance plan already contains the full identifier.
        names = {query["symbol"]}
        if target["path"].endswith((".ts", ".tsx")):
            names.add("$" + query["symbol"])
        require(row["target"] == target and row["name"] in names,
                f"{label}: changed workspace search")
        require(type(row["matches"]) is int and row["matches"] == 1
                and type(row["results"]) is int and row["results"] >= 1,
                f"{label}: absent or duplicated declaration")
        require(type(row["rank"]) is int and type(row["exactNames"]) is int
                and 1 <= row["rank"] <= row["exactNames"] <= row["results"],
                f"{label}: target outside the exact-name group")
        targets.add((target["path"], target["line"], target["character"]))
    return len(targets)


def symbol_targets(base, meta, accuracy, second):
    folder = base / "symbol-targets"
    if not folder.exists():
        return {}
    result = {}
    for key in ("ts", "rs", "lua"):
        proof = read(folder / f"{key}.json")
        check_binary(meta, proof["server"])
        plan = read(base / "performance" / "1" / "raw" / f"{key}-one-cold.json.gz")["plan"]
        require(proof["inputs"]["trace"] == plan["inputs"][key], f"{key}: stale trace")
        selected = plan["queries"][key]
        samples = {"trace": [selected[i % len(selected)] for i in range(100)]}
        if key == "ts":
            for sample, scores in (("plans", accuracy[key]), ("second", second[key]["accuracy"])):
                require(all(proof["inputs"][sample][k] == scores[k] for k in ("sourceSha256", "planSha256")),
                        f"{key}: stale {sample} workspace targets")
                samples[sample] = read(HERE / "accuracy" / sample / f"{key}.json")["queries"]
        result[key] = {}
        for sample, queries in samples.items():
            modes = proof["replies"]
            stats = {}
            for mode in ("onDemand", "preload"):
                rows = modes[mode][sample]
                stats["targets"] = checked_search_rows(rows, queries, f"{key} {mode} {sample}")
                stats[mode] = len(rows)
            require(modes["onDemand"][sample] == modes["preload"][sample],
                    f"{key}: search counts or targets differ by mode")
            result[key][sample] = stats
    return result


def analyze(base):
    meta = read(base / "environment.json")
    require(1 <= meta["repetitions"] <= 10, "invalid trial count")
    accuracy = {key: agreement(base / "accuracy", meta, key) for key in ALL}
    strict = {key: verification(base, meta, key, accuracy[key]) for key in ALL}
    second = second_sample(base / "second", meta)
    checks = {lang: functional(base / "contracts", meta, lang) for lang in CASES}
    memory = {lang: soak(base / "soak", meta, lang) for lang in CASES}
    longer = {lang: soak(base / "long-soak", meta, lang, 120000) for lang in ("typescript", "rust")}
    measurements = {}
    for group in GROUP_NAMES:
        pair = {}
        for side in SIDES:
            pair[side] = {}
            for cache in CACHES:
                trials = []
                for i in range(1, meta["repetitions"] + 1):
                    folder = base / "performance" / str(i)
                    stem = f"{group}-{side}-{cache}"
                    summary = read(folder / "summary" / (stem + ".json"))
                    raw = read(folder / "raw" / (stem + ".json.gz"))
                    validate_trace(summary, raw, meta, accuracy, group, side, cache)
                    trials.append(raw)
                pair[side][cache] = aggregate(trials)
                for k in ("settings", "planSha256"):
                    require(pair[side][cache][k] == pair["one"]["cold"][k], f"{group}: workloads differ")
        measurements[group] = pair
    return {"environment": meta, "accuracy": accuracy, "checks": checks, "second": second,
            "jumpSets": verify_sessions(session_records(base), meta["one"]),
            "workspaces": verified_workspaces(base / "workspaces", meta["one"]),
            "alternatives": verified_alternatives(base / "alternatives", meta),
            "receivers": verified_alternatives(base / "alternatives/receivers", meta, RECEIVERS)["ts"],
            "symbolTargets": symbol_targets(base, meta, accuracy, second),
            "goBindings": verify_go_bindings(base, meta),
            "zigSource": source_only(base, meta["one"]),
            "strict": strict, "measurements": measurements, "soak": memory, "longSoak": longer,
            "service": service_lifetime(base / "service/kafka.json", meta["one"]),
            "extra": supplemental(base / "extra", meta["one"]["sha256"])}
