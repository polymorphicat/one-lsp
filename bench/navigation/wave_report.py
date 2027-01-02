"""Recheck and render the language preview reports without launching any server."""
import argparse
from collections import Counter
from copy import deepcopy
import gzip
from hashlib import sha256
import json
from math import isfinite
from pathlib import Path
import re
from statistics import median

from . import contracts, record, repositories as repos
from .native_probe import METHODS, PROJECTS, summary
from .scoring import compare
from .verify_lifecycle import MIB, check_memory
from preview_contracts import CHECKS, PREVIEWS

MODES = contracts.MODES
TRIALS = {
    "elixir-long": ("Elixir, longer wait", 120, 30, 75),
    "elixir-ready": ("Elixir, build and index markers", 120, 30, 2),
    "julia-long": ("Julia, longer request limit", 120, 120, 2),
    "r-repeat": ("R, automatic, one CPU", 120, 30, 2),
    "r-long": ("R, automatic, diagnostics off", 65, 45, 40),
    "r-lazy": ("R, lazy, default diagnostics", 120, 30, 2),
    "r-lazy-quiet": ("R, lazy, diagnostics off", 120, 30, 2),
    "ruby-repeat": ("Ruby, one CPU", 120, 30, 2),
    "ruby-long": ("Ruby, one CPU, longer wait", 120, 30, 15),
    "swift-long": ("Swift, longer wait", 120, 30, 15),
}


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def digest(value):
    return sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()


def archive(root, key):
    with gzip.open(root / (key + ".json.gz"), "rt", encoding="utf-8") as f:
        return json.load(f)


def file_numbers(key, run, *, decode):
    """Lossless numbering over the public manifest. Unknown files cannot be exported."""
    names = sorted({at[0] for s in repos.SITES[key] for op in ["site", *repos.methods(s)]
                    for at in ([s[op]] if op == "site" else s[op])})
    mapped = deepcopy(run)
    for row in mapped["rows"]:
        for point in [row["site"], *row["expected"], *row["missing"], *row["extra"], *row["reply"]["locations"]]:
            if decode:
                require(type(point[0]) is int and 0 <= point[0] < len(names), "unknown file number")
                point[0] = names[point[0]]
            else:
                point[0] = names.index(point[0])
    return mapped


def projects(data, server):
    require(set(data) == set(MODES), "project modes changed")
    for mode, runs in data.items():
        require(runs.keys() == repos.REPOS.keys(), "project set changed")
        for key, run in runs.items():
            repos.validate(file_numbers(key, run, decode=True), key, mode, server)
    totals = {k: r["summary"] for k, r in data["onDemand"].items()}
    require(totals == {k: r["summary"] for k, r in data["preload"].items()}, "index modes disagree")
    return totals


def editors(data, server):
    require(set(data) == {"cycle", "distinct"}, "editor schedules changed")
    for schedule, entries in data.items():
        require(entries.keys() == PREVIEWS.keys(), "editor languages changed")
        for key, row in entries.items():
            case = PREVIEWS[key]
            require(row["language"] == key and row["sha256"] == server["sha256"] and
                    row["distinctEdits"] is (schedule == "distinct") and row["editCycles"] == 120 and
                    row["navigationTarget"] == case.case.symbol and row["completionTarget"] == case.completion and
                    row["spacing"] == list(case.spacing) and row["diagnosticMode"] == "syntaxOnly" and
                    row["expectedRenameSites"] == 2 + case.explicit_import, "editor input changed")
            require(row["checks"].keys() == CHECKS and all(v is True for v in row["checks"].values()) and
                    row["passed"] == len(CHECKS) and not row["failed"] and not row["unavailable"] and
                    row["peakProcesses"] == 1 and row["wrongTargets"] == 0, "failed editor check")


def lifecycle(data, server):
    require((data["system"], data["machine"], data["python"]) == ("Linux", "x86_64", "3.12.14"),
            "lifecycle platform changed")
    require(data["passed"] is True and data["executableSha256"] == server["sha256"] and
            (data["rounds"], data["maxRssGrowthMiB"], data["caseTimeoutSeconds"]) == (24, 32, 90),
            "lifecycle settings changed")
    todo = {(k, m) for k in PROJECTS for m in MODES}
    for run in data["runs"]:
        key = run["language"]
        require((key, run["mode"]) in todo, "unexpected lifecycle run")
        todo.remove((key, run["mode"]))
        project = contracts.PROJECTS["source-" + key]
        require(run["caseSha256"] == project.digest and run["version"] == server["version"] and
                run["stage"] == "passed" and run["cleanExits"] == 3 and
                (run["verifiedRequests"], run["verifiedEmpty"]) == (128, 28), "lifecycle run changed")
        n = len(project.files)
        expected = dict(cold=(0, n, n), warm=(n, 0, 0), dirty=(n, 0, 0), discarded=(n + 2, 0, 0),
                        saved=(n + 2, 0, 1), isolated=(0, n, n), restart=(n - 1, 1, 1),
                        watched=(n, 1, 1), unchanged=(n, 1, 1), restored=(n + 1, 1, 1))
        require(run["checkpoints"].keys() == expected.keys(), "missing cache checkpoint")
        for stage, row in run["checkpoints"].items():
            require((row["hits"], row["misses"], row["writes"]) == expected[stage] and
                    min(row["diskBytes"], row["rssBytes"], row["indexBytes"]) > 0, "cache counts changed")
        mem = run["memory"]
        samples = mem["samples"]
        require(len(samples) == data["rounds"] and all(len(p) == 2 for p in samples), "incomplete memory series")
        checked = check_memory(samples, data["maxRssGrowthMiB"] * MIB)
        require(all(mem[k] == v for k, v in checked.items()), "memory summaries changed")
    require(not todo, "missing lifecycle run")


def probe(key, raw, server, side):
    """Rescore each target set, retaining errors and capability exclusions separately."""
    run = file_numbers(key, raw, decode=True)
    pin = repos.identity(key, "onDemand")
    for field in ("key", "revision", "treeSha256", "sitesSha256"):
        require(run[field] == pin[field], f"{key}: different {field}")
    budget = TRIALS[side][1:] if side in TRIALS else (120, 30, 2)
    require(tuple(run[k] for k in ("startupTimeoutSeconds", "timeoutSeconds", "settleSeconds")) == budget
            and run["platform"] == ["Linux", "x86_64"] and run["python"] == "3.12.14",
            "different probe conditions")
    require(len(set(run["advertised"])) == len(run["advertised"]) and set(run["advertised"]) <= set(METHODS),
            "unrecognized advertised methods")
    if side == "one":
        options = {"languages": [key], "indexMode": "onDemand", "disableIndexCache": True}
        require(run["reportedVersion"] == server["version"] and
                run["configSha256"] == digest({"initializationOptions": options}), "different One LSP probe")
    if side == "elixir-ready":
        marker = run.get("readiness", {})
        require(marker.get("ready") is True and marker.get("compiledPlugConn") is True and
                marker.get("spitfireTaskError") is True, "missing readiness evidence")
    require(("readiness" in run) == (side == "elixir-ready") and "failure" not in run, "probe not ready")
    rss = run["rss"]
    require(rss["samples"] > 0 and rss["sampleTargetMs"] == 50 and rss["peakRssMiB"] > 0 and
            rss["peakProcesses"] >= 1, "invalid memory observations")
    plan = ((s, op) for s in repos.SITES[key] for op in repos.methods(s))
    for (site, op), row in zip(plan, run["rows"], strict=True):
        require(row["site"] == site["site"] and row["method"] == op, "different request")
        answer, ms = row["reply"], row["ms"]
        if op in run["advertised"]:
            require(type(ms) in (int, float) and isfinite(ms) and ms >= 0 and
                    bool(answer.get("unsupported")) == (answer.get("error") == -32601), "bad timing or error")
        else:
            require(ms is None and answer == {"locations": [], "unsupported": True}, "unadvertised request")
        score = compare(site[op], answer)
        status = score["status"]
        score["status"] = {"empty": "missing", "partial": "missing", "extra": "wrong"}.get(status, status)
        if answer.get("error") == "timeout":
            score["status"] = "timeout"
        require(all(row[k] == v for k, v in json.loads(json.dumps(score)).items()), "different native score")
    require(run["byMethod"] == summary(run["rows"]), "different probe totals")
    return run


def probes(data, server):
    require(set(data) == {"one", "control", "trials", "setup"} and
            set(data["one"]) == set(data["control"]) == set(PROJECTS) and
            data["trials"].keys() == TRIALS.keys(), "missing probe records")
    for side in ("one", "control", "trials"):
        for tag, run in data[side].items():
            key = tag.split("-")[0]
            probe(key, run, server, tag if side == "trials" else side)
            if side == "trials":
                for field in ("serverVersionLabel", "configSha256"):
                    require(run[field] == data["control"][key][field], "different trial input")
    require(data["setup"]["status"] == "timeout" and data["setup"]["requests"] == 0 and
            data["setup"]["limitSeconds"] == 265, "unrecognized setup trial")


def markdown(rows):
    head, *body = rows
    def line(row):
        return "| " + " | ".join(map(str, row)) + " |"
    return "\n".join(map(line, [head, ["---"] * len(head), *body]))


def names(key):
    project = repos.REPOS[key]
    titles = {"clojure": "Ring", "ruby": "Rack", "r": "Shiny", "elixir": "Plug", "perl": "Mojo"}
    return record.NAMES[project["language"]], titles.get(key, project["name"])


def overview(server, sessions, totals, life):
    ordered = sessions["onDemand"]
    previews = [entry for key, entry in ordered["projects"].items()
                if key.removeprefix("source-") in PROJECTS]
    requests = sum(p["summary"]["requests"] for p in previews)
    empty = sum(p["summary"]["zero"] for p in previews)
    first = sum(p["first"]["requests"] for p in previews)
    groups = [["Projects", "Sites", "Site and method pairs", "Expected empty", "Exact per mode"]]
    rows = [["Language", "Project", "Revision prefix", "Sites", "Pairs", "On demand", "Preload"]]
    for label, keys in (("Previews", PROJECTS), ("Earlier languages", sorted(set(totals) - set(PROJECTS))),
                        ("All", list(totals))):
        counts = Counter()
        for k in keys:
            sites = len(repos.SITES[k])
            pairs = sum(len(repos.methods(s)) for s in repos.SITES[k])
            counts.update(totals[k], sites=sites, pairs=pairs)
            if label != "All":
                score = record.score(totals[k])
                rows.append([*names(k), "`" + repos.REPOS[k]["revision"][:12] + "`", sites, pairs, score, score])
        groups.append([f"{label} ({len(keys)})", counts["sites"], counts["pairs"], counts["zero"], record.score(counts)])
    peak = max(r["memory"]["peakRssBytes"] for r in life["runs"]) / MIB
    growth = max(r["memory"]["medianRssGrowthBytes"] for r in life["runs"]) / MIB
    return f"""# Navigation and editing on 27 languages

[Preview scope and limits](../../../docs/language-preview.md) · [Every fixture lookup](NAVIGATION.md) · [Language-server comparison](NATIVE.md) · [Methods and reproduction](REPORT.md)

**Source build after 0.28.0** · Debian 13.7 x86-64 · [Build and archive digests](environment.json)

Source revision `{server["revision"]}`

## Cross-file navigation in public projects

{markdown(groups)}

The [pinned sites](../../navigation/sites.json) test selected definitions, declarations and implementations. Each site with *n* methods starts *n* fresh processes per mode, varying which method runs first. All methods run on the original caller, after an unsaved change to an unknown name and after undo. That gives 3 × *n*² replies per site. The repeat count measures stability under these changes. It cannot establish accuracy across each project.

## Editor and navigation fixtures

- The ten previews passed **{requests}/{requests}** ordered requests in each configuration, including {empty} expected empty replies. Each configuration also passed {first} isolated first requests. The full suite passed **{record.score(ordered["summary"])}** ordered requests and **{record.score(ordered["first"]["summary"])}** isolated first requests. Each used a workspace, overlay snapshot and pinned snapshot in both `onDemand` and `preload` modes.
- Each preview passed **{len(CHECKS)}/{len(CHECKS)} [editor checks](editors.json.gz)** on one fixture with an unrelated same-name declaration. Both the three-buffer cycle and the distinct-edit run used 120 edits. The checks include hover, symbol search, syntax repair, exact rename edits and formatting stability. R, Swift and Julia complete a local name in this fixture. SQL completes a CTE.
- All **{len(life["runs"])} [cache and isolation runs](lifecycle.json.gz)** passed across the two modes. Each used {life["rounds"]} measured edit rounds and three clean exits. The largest sampled process RSS during the measured edit pairs was {peak:.1f} MiB. The largest change between the first and last quarter medians was {growth:.1f} MiB. A bounded run cannot rule out memory leaks.

## Project results

The ten previews appear first. The [normalized replies](projects.json.gz) retain exact revision and tree digests. File numbers refer to [the request manifest](../../navigation/sites.json). Each mode was checked independently.

{markdown(rows)}

## Offline check

From the repository root, run

```sh
cd bench
python3 -B -m navigation.wave_report results/language-wave
```

This rechecks the recorded replies, summaries and generated tables in memory. It starts no servers and downloads no dependencies. See [the evidence guide](REPORT.md) for what can be independently recomputed.
"""


def outcomes(rows):
    counts = Counter(r["status"] for r in rows)
    order = ("exact", "missing", "wrong", "invalid", "timeout", "error", "unsupported")
    words = [f"{counts[s]} {s}" + ("s" if counts[s] > 1 and s in {"timeout", "error"} else "")
             for s in order if counts[s]]
    return ", ".join(words) or "—"


def native_report(data):
    methods = [["Method", "Planned", "Shared", "One LSP on shared", "Controls on shared"]]
    details = [["Language", "Installed control", "Shared", "Definition", "Declaration", "Implementation"]]
    times = [["Language", "Initialize (ms)", "First reply or timeout (ms)", "Peak RSS (MiB)",
              "Paired definitions", "Paired median (ms)"]]
    trials = [["Separate trial", "Wait / limit (s)", "Definition", "Declaration", "Implementation"]]
    all_pairs = []
    for key in PROJECTS:
        a, b = data["one"][key], data["control"][key]
        pairs = list(zip(a["rows"], b["rows"], strict=True))
        all_pairs.extend(pairs)
        matching = [(x["ms"], y["ms"]) for x, y in pairs if x["method"] == "definition"
                    and x["status"] == y["status"] == "exact"]
        lang = names(key)[0]
        shared = sum("unsupported" not in (x["status"], y["status"]) for x, y in pairs)
        details.append([lang, b["serverVersionLabel"], f"{shared}/{len(pairs)}",
                        *(outcomes(r for r in b["rows"] if r["method"] == m) for m in METHODS)])
        times.append([lang, *(f"{a[k]:,.1f} / {b[k]:,.1f}" for k in ("launchToInitializeMs", "launchToFirstQueryEndMs")),
                      f'{a["rss"]["peakRssMiB"]:,.1f} / {b["rss"]["peakRssMiB"]:,.1f}', len(matching),
                      " / ".join(f"{median(t):,.3f}" for t in zip(*matching)) or "—"])
    for method in (*METHODS, "All"):
        plan = [(x, y) for x, y in all_pairs if method == "All" or x["method"] == method]
        shared = [(x, y) for x, y in plan if "unsupported" not in (x["status"], y["status"])]
        methods.append([method, len(plan), len(shared), outcomes(x for x, _ in shared), outcomes(y for _, y in shared)])
    for tag, (label, _, limit, delay) in TRIALS.items():
        run = data["trials"][tag]
        trials.append([label, f"{delay} / {limit}",
                       *(outcomes(r for r in run["rows"] if r["method"] == m) for m in METHODS)])
    return f"""# Navigation at 29 caller positions

[Project results](README.md) · [Control setups](REPORT.md#server-setups) · [Normalized probe replies](probes.json.gz)

Each pair uses the same project revision, source tree, caller position, method and expected targets. The [probe](../../navigation/native_probe.py) opened only the caller, waited two seconds and requested each listed method once per site. Initialization had 120 seconds and each navigation request had 30 seconds. This fixed wait cannot establish readiness.

{markdown(methods)}

Shared requests exclude unadvertised methods and method-not-found replies. Timeouts and other errors still count. Exact results contain precisely the expected files and zero-based UTF-16 token starts. Missing covers empty or partial replies. Wrong includes extra or different locations. A timeout leaves the eventual result unknown.

## Controls by language

Method columns include unsupported requests. A dash means none was planned. The installed control version came from the test setup. Only some servers reported versions during initialization.

{markdown(details)}

Julia and Perl returned the expected file and line on all four differing definitions, at column 0 instead of 9 and 4 respectively. Clojure declarations selected imports in the caller. The expected locations were the defining forms. Swift returned declaration error `-32001`. Some servers reserve implementation for callbacks, protocols or dispatch, while these queries include ordinary functions.

## Observed time and process memory

Values are **One LSP / control**. Initialization starts at launch. The first reply or timeout includes the fixed wait. Each median uses only the same definition requests that both servers answered exactly, excluding launch and the fixed wait.

{markdown(times)}

One session per project and server ran on a shared Linux x86-64 host. Two CPUs were available except for the Haskell and Elixir controls, which had one. RSS sums sampled resident memory across the process tree through the query phase. Sampling targeted 50 ms, excluded shutdown and may miss peaks or double-count shared pages. The small samples, setup differences and unequal session durations prevent conclusions about steady-state speed or feature parity.

## Separate trials

These trials used the same caller positions and expected targets. They do not enter the primary totals. The wait is per open and the limit is per request. All separate R and Ruby trials used one CPU.

{markdown(trials)}

Longer waits improved Swift and Elixir definitions. Expert was still indexing after the 75-second wait. Its marker trial waited an additional {data["trials"]["elixir-ready"]["readiness"]["extraWaitMs"]/1000:.1f} seconds for build and index evidence. Both longer Elixir trials logged a test-module analysis failure. Lazy R indexing resolved all three definitions. Julia's longer request limit produced a first reply at column zero. A separate Swift index barrier timed out after {data["setup"]["limitSeconds"]:g} seconds before navigation began.
"""


def render(root, environment):
    server = environment["one"]
    require(re.fullmatch(r"[0-9a-f]{64}", server["revision"]) and
            re.fullmatch(r"[0-9a-f]{64}", server["sha256"]), "invalid build identity")
    require(environment["system"] == "Debian 13.7" and environment["machine"] == "x86_64" and
            environment["python"] == "3.12.14" and environment["psutil"] == "7.2.2",
            "different platform")
    keys = (*contracts.SESSIONS.values(), "projects", "editors", "lifecycle", "probes")
    actual = {name: sha256((root / name).read_bytes()).hexdigest() for name in (k + ".json.gz" for k in keys)}
    require(actual == environment["archives"], "evidence archive changed")
    sessions = {kind: archive(root, key) for kind, key in contracts.SESSIONS.items()}
    counts = contracts.verify_sessions(sessions, server)
    totals = projects(archive(root, "projects"), server)
    editors(archive(root, "editors"), server)
    life, native = archive(root, "lifecycle"), archive(root, "probes")
    lifecycle(life, server)
    probes(native, server)
    return {"NAVIGATION.md": record.render(server, counts, sessions["workspace"]),
            "README.md": overview(server, counts, totals, life), "NATIVE.md": native_report(native)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("results", type=Path)
    parser.add_argument("--revision", help="set the tested source commit and regenerate tables from checked archives")
    args = parser.parse_args()
    path = args.results / "environment.json"
    environment = json.loads(path.read_bytes())
    if args.revision is not None:
        environment["one"]["revision"] = args.revision
    pages = render(args.results, environment)
    if args.revision is not None:
        for name, text in pages.items():
            (args.results / name).write_text(text, encoding="utf-8")
        path.write_text(json.dumps(environment, indent=2) + "\n", encoding="utf-8")
    else:
        for name, text in pages.items():
            require((args.results / name).read_text(encoding="utf-8") == text, f"{name} differs from verified results")
    print("Verified fixture sessions, project replies, editor checks, lifecycle samples and comparison probes.")


if __name__ == "__main__":
    main()
