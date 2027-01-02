#!/usr/bin/env python3
"""Audit three packed TypeScript trials and publish a path-free numerical record.

Use the repository's compare_navigation.py --verify-gains before this program.
No server, network access, checkout or imported benchmark module is needed here.
"""
import argparse
import gzip
import hashlib
import json
import math
from pathlib import Path
import re
from statistics import median


SCHEMA = "one-lsp-ts-navigation-v1"
SIDES = ("before", "after", "native")
REPS = (1, 2, 3)
NAV = ("definition", "references")
OPS = (*NAV, "documentSymbol", "workspaceSymbol", "edit")
PANELS = {"A": "plans", "B": "second"}
IDS = ("soloA", "soloB", "serialA", "serialB", "cold", "warm")
TITLES = dict(zip(IDS, ("Refs only A", "Refs only B", "Paired A", "Paired B", "Cold burst", "Warm burst")))
VSCODE = "f1a4fb101478ce6ec82fe9627c43efbf9e98c813"
RELEASE = "75607b56cdd53a1a877cde29c93ba21c9ebac19981493ff0f282ceeef726b058"
PLANS = {
    "A": "f9c73a472310504041cf5f5be3bf82e154b4eb3fbe2d432f55227fd1ad9f4009",
    "B": "2a7267faf8aa5887ea0b6b86c057d4c3c77b57407657821f2d59cfc4cac96a43",
}
SOURCES = {
    "A": "30ba4cb8b936949afe590466635327744032aae682e182036dc65ab066d429e3",
    "B": "dadda5fd9e66b02187ad68886bc7a86ca9c25d45064f0d43a311aff9d4a9c2d4",
}
BURST = "30c5b150f047b03452c8106c84061b8a250d9172dc76aa7ee29cade90b5f5805"
SETTINGS = dict(files=20, edits=50, requests=100, concurrency=8, startup_timeout=180,
                timeout=90, edit_timeout=5)
PROJECT = dict(repo="microsoft/vscode", revision=VSCODE, planSha256=PLANS["A"], sourceSha256=SOURCES["A"])
SOURCE = dict(repo="microsoft/vscode", revision=VSCODE, planSha256=PLANS,
              sourceSha256=SOURCES, burstSha256=BURST)
FIELDS = ("old", "current", "native", "shared", "missingDeclaration", "nativeExternal",
          "sameAsOld", "sameAsNative", "oldCaller", "currentCaller", "nativeCaller")


def check(ok, problem):
    if not ok:
        raise ValueError(problem)


def sha(raw):
    return hashlib.sha256(raw).hexdigest()


def serialise(value):
    return json.dumps(value, separators=(",", ":"), allow_nan=False).encode()


def read(path):
    with (gzip.open if path.suffix == ".gz" else open)(path, "rb") as stream:
        return json.load(stream)


def valid_number(x):
    return type(x) in (int, float) and math.isfinite(x) and x >= 0


def us(ms):
    check(valid_number(ms) and round(ms, 3) == ms, "invalid measured milliseconds")
    return round(ms * 1000)


def quantiles(samples):
    xs = sorted(samples)
    check(xs and all(type(x) is int and x >= 0 for x in xs), "invalid timing")
    return {f"p{q}Ms": xs[(q * len(xs) + 99) // 100 - 1] / 1000 for q in (50, 95, 99)}


def check_stats(samples, reported):
    values = quantiles(samples)
    wanted = dict(n=len(samples), responses=len(samples), valid=len(samples),
                  empty=0, miss=0, errors=0, timeouts=0, validLatency=values, **values)
    check(reported == wanted, "invalid status or percentile mismatch")


def point(q):
    return q["path"], q["line"], q["character"]


LABELS = {"before": "0.28.0", "after": "0.29.0", "native": "Native"}


def schema(d):
    check(d["schema"] == SCHEMA and d["source"] == SOURCE, "source or schema changed")
    check(d["currentVersion"] == "0.29.0", "unexpected version")
    check(re.fullmatch("[0-9a-f]{64}", d["currentSha256"]) and d["currentSha256"] != RELEASE,
          "invalid executable identity")
    check(d["previousSha256"] == RELEASE, "wrong 0.28.0 control")
    check(not d["revision"] or re.fullmatch(r"(?:[a-f0-9]{40}|[a-f0-9]{64})", d["revision"]),
          "need a full 40 or 64 character revision")
    check(re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", d["python"]), "unexpected Python version")
    check(d["native"] == {"typescript-language-server": "6.1.0", "typescript": "5.9.3"},
          "wrong native versions")


def identities(report, expected, revision):
    check(report["trials"] == 3 and report["inputs"] == {"ts": PROJECT},
          "require three complete trials of the frozen project")
    builds = report["builds"]
    previous, current, native = builds["before"]["one"], builds["after"]["one"], builds["native"]["ts"]
    check(previous["version"] == "0.28.0" and expected == current["sha256"], "wrong One LSP build")
    check(all(x["platform"] == ["Linux", "x86_64"] and x["python"] == previous["python"]
              for x in (previous, current, native)), "platform or Python differs")
    check(native["tsc"] == "Version 5.9.3", "wrong TypeScript version")
    d = dict(schema=SCHEMA, source=SOURCE, revision=revision,
             currentVersion=current["version"], currentSha256=expected, previousSha256=previous["sha256"],
             native={"typescript-language-server": native["version"], "typescript": "5.9.3"},
             python=previous["python"], groups={k: {} for k in IDS}, serialFields=list(FIELDS),
             serialChecks={}, burstChecks={})
    schema(d)
    return d


def memory(row, points, period):
    check(row["sampleTargetMs"] == period and len(points) == row["samples"] > 0, "RSS sampling mismatch")
    start, end = row["steadyWindowMs"]
    settled = [p["rssMiB"] for p in points if start <= p["atMs"] < end and p["roots"] == 1]
    peak = max(p["rssMiB"] for p in points)
    check(len(settled) == row["steadySamples"] > 0 and peak == row["peakRssMiB"] and
          round(median(settled), 3) == row["steadyRssMiB"] > 0, "RSS series mismatch")
    return {"peakMiB": peak, "steadyMiB": row["steadyRssMiB"]}


def fingerprint(row):
    check(row.get("status", "valid") == "valid" and not row.get("error") and
          row["malformed"] == row["duplicates"] == 0 and type(row["external"]) is int and
          row["external"] >= 0 and re.fullmatch("[0-9a-f]{64}", row["rangesSha256"]), "bad navigation result")
    n = row["results"] if "results" in row else len(row["locations"])
    check(n > 0, "empty result")
    return n, row["external"], row["rangesSha256"]


def exact_start(row, target):
    check(fingerprint(row)[:2] == (1, 0) and row["locations"] == [list(point(target))],
          "definition start differs from frozen target")


def canonical_ranges(query, row):
    width = len(query["symbol"].encode("utf-16-le")) // 2
    spans = [(path, line, col, line, col + width) for path, line, col in row["locations"]]
    check(width > 0 and spans == sorted(set(spans)) and sha(serialise(spans)) == row["rangesSha256"],
          "changed range evidence does not round-trip")
    return set(spans)


def serial_input(root, panel, trial, side, servers, solo):
    name = "ts-native" if side == "native" else "ts-one"
    path = root / ("solo" if solo else "serial") / str(trial) / PANELS[panel] / side
    server = dict(servers[side]["ts" if side == "native" else "one"])
    if solo:
        path /= "references-only"
    else:
        server["startupAnchor"] = True
    trace = read(path / "raw" / (name + ".json.gz"))
    rss = read(path / "memory" / (name + ".json"))
    check(trace["server"] == server == rss["server"] and
          trace["planSha256"] == PLANS[panel] == rss["planSha256"] and
          trace["sourceSha256"] == SOURCES[panel] and trace["timeout"] == 90, "serial identity changed")
    check(len(trace["replies"]) == len(trace["requestMs"]) == 100, "incomplete serial sample")
    methods = ("references",) if solo else NAV
    check(all(set(row) == set(methods) for row in trace["replies"] + trace["requestMs"]),
          "serial method mismatch")
    out = memory(rss, rss["memory"], 75)
    out["us"] = {m: [us(row[m]) for row in trace["requestMs"]] for m in methods}
    return trace, out


def record_serial(root, panel, trial, side, report, d, queries):
    full, paired = serial_input(root, panel, trial, side, report["builds"], False)
    solo, timed = serial_input(root, panel, trial, side, report["builds"], True)
    check(solo["profile"] == "references-only" and
          all(x["references"] == y["references"] for x, y in zip(full["replies"], solo["replies"])),
          "independent references differ from paired replies")
    attempts = solo["firstAttempts"]
    first = solo["replies"][0]["references"]["locations"]
    check(attempts and attempts[-1]["ready"] is True and attempts[-1]["sites"] == len(first) and
          list(point(queries[0])) in first and all(a["ready"] is False for a in attempts[:-1]),
          "missing first known caller")
    first_ms, launch = timed["us"]["references"][0] / 1000, solo["firstReplyFromLaunchMs"]
    check(sum(us(a["ms"]) for a in attempts) <= us(first_ms) + len(attempts)
          and us(first_ms) <= us(launch), "invalid first response timings")
    timed.update(launchMs=launch, attempts=len(attempts))
    audited = report["referencesOnly"][PANELS[panel]][side]["trials"][trial-1]
    check(audited == dict(launchMs=launch, attempts=len(attempts), firstMs=first_ms,
                          p95Ms=quantiles(timed["us"]["references"])["p95Ms"],
                          peakMiB=timed["peakMiB"], steadyMiB=timed["steadyMiB"]),
          "independent trial differs from comparison")
    for group, row in (("serial", paired), ("solo", timed)):
        d["groups"][group+panel].setdefault(side, []).append(row)
    return full["replies"]


def serial(root, panel, queries, report, d, additions, proofs):
    control = report["serial"][PANELS[panel]]
    current = control["after"]
    gains = []
    rows = d["serialChecks"][panel] = []
    first, varying = {}, {(b, op): set() for b in SIDES for op in NAV}
    for trial in REPS:
        sides = [record_serial(root, panel, trial, b, report, d, queries) for b in SIDES]
        trial_rows = []
        for slot, (q, old, new, ref) in enumerate(zip(queries, *sides, strict=True)):
            for side, pair in zip(SIDES, (old, new, ref)):
                exact_start(pair["definition"], q["definition"])
                for method in NAV:
                    sig = fingerprint(pair[method])
                    if first.setdefault((side, method, slot), sig) != sig:
                        varying[side, method].add(slot)
            check(old["definition"] == new["definition"] == ref["definition"],
                  "definition range disagreement, review before publishing")
            prior, ours, native = (pair["references"] for pair in (old, new, ref))
            check(not (prior["external"] or ours["external"]), "external One LSP locations")
            if prior != ours:
                a, b, c = (canonical_ranges(q, row) for row in (prior, ours, native))
                check(a < b and b-a <= c, "lost or unconfirmed ranges")
                additions.update(b-a)
                gains.append({"trial": trial, "index": slot, "added": [list(x) for x in sorted(b-a)]})
                if trial == 1 and panel == "A":
                    proofs[slot] = (fingerprint(prior), fingerprint(ours))
            a, b, c = (set(map(tuple, row["locations"])) for row in (prior, ours, native))
            check([len(a), len(b), len(c)] == [len(x["locations"]) for x in (prior, ours, native)],
                  "duplicate local start")
            loc = point(q)
            trial_rows.append([len(a), len(b), len(c), len(b & c), int(point(q["definition"]) in c-b),
                               native["external"], int(prior == ours), int(ours == native),
                               int(loc in a), int(loc in b), int(loc in c)])
        rows.append(trial_rows)
        del sides
    check(gains == current["verifiedReferenceGains"], "verified gains differ from comparison")
    for b in SIDES:
        check(control[b]["unstableQueries"] == {op: sorted(varying[b,op]) for op in NAV} and
              not varying[b,"definition"], "stability mismatch")
        check(len(report["referencesOnly"][PANELS[panel]][b]["trials"]) == 3,
              "unexpected independent trial count")
    check(not varying["after","references"], "unstable current references")
    d.setdefault("varyingReferenceSlots", {})[panel] = {b: sorted(varying[b,"references"]) for b in SIDES}


def burst(root, cache, report, d, queries, proofs):
    checks = d["burstChecks"][cache] = []
    unions = {}
    for trial in REPS:
        runs = []
        for side in SIDES:
            kind = "native" if side == "native" else "one"
            trace = read(root / str(trial) / side / "raw" / f"ts-{kind}-{cache}.json.gz")
            s, plan = trace["summary"], trace["plan"]
            check(s["servers"] == report["builds"][side] and s["settings"] == SETTINGS and
                  s["cache"] == cache and s["side"] == kind and s["group"] == "ts" and not s["failure"] and
                  s["inputs"] == plan["inputs"] == {"ts": PROJECT} and
                  s["planSha256"] == BURST == sha(json.dumps(plan, sort_keys=True).encode()), "burst identity")
            qs = plan["queries"]["ts"]
            check(len(qs) == 11 and s["openFiles"] == len(plan["files"]) == 20, "invalid burst plan")
            events = trace["events"]
            startup = [e for e in events if e["method"] == "first"]
            check(len(startup) == s["firstAttempts"]["ts"] > 0 and startup[-1]["status"] == "valid"
                  and valid_number(s["ttfrMs"]), "invalid startup results")
            exact_start(startup[-1], qs[0]["definition"])
            out = memory(s, trace["memory"], 50)
            out.update(ttfrMs=s["ttfrMs"], attempts=len(startup), us={})
            navigation = []
            for m in OPS:
                data = [e for e in events if e["method"] == m]
                check(len(data) == (50 if m == "edit" else 100) and all(e["status"] == "valid" for e in data),
                      "incomplete burst or invalid status")
                out["us"][m] = [us(e["ms"]) for e in data]
                check_stats(out["us"][m], s["operations"][m])
            for e in events:
                if e["method"] not in NAV:
                    continue
                i, j = divmod(len(navigation), 2)
                check((e["method"], e["index"], e["batch"]) == (NAV[j], i % 11, i // 4),
                      "burst navigation order")
                if not j:
                    exact_start(e, qs[i % 11]["definition"])
                navigation.append(fingerprint(e))
            d["groups"][cache].setdefault(side, []).append(out)
            runs.append(navigation)
        changed, same, old_native = 0, 0, 0
        for i, (old, current, native) in enumerate(zip(*runs, strict=True)):
            which = (i // 2) % 11
            if i % 2 == 0:
                check(old == current == native, "burst definition differs")
                continue
            check(unions.setdefault(which, (old, current)) == (old, current), "inconsistent repeated burst reply")
            same += int(current == native)
            old_native += int(old == native)
            if old != current:
                check(current == native and qs[which] in queries and
                      proofs.get(queries.index(qs[which])) == (old, current), "unverified changed burst reply")
                changed += 1
        checks.append(dict(changed=changed, matchesNative=same, oldMatchesNative=old_native))
    return unions


def flatten(seqs):
    return [x for row in seqs for x in row]


def series(runs, method):
    data = [run["us"][method] for run in runs]
    check(len(data) == 3 and all(len(xs) == (50 if method == "edit" else 100) for xs in data),
          "bad repetition size")
    return data


def stats(d):
    output = {}
    for name in IDS:
        group = d["groups"][name]
        kinds = OPS if name in ("cold", "warm") else ("references",) if name.startswith("solo") else NAV
        output[name] = {}
        for side in SIDES:
            runs = group[side]
            check(len(runs) == 3 and all(set(row["us"]) == set(kinds) for row in runs), "wrong trial count")
            check(len({tuple(x["us"]["references"]) for x in runs}) == 3, "duplicated reference timing sequence")
            peaks = [row["peakMiB"] for row in runs]
            steady = [row["steadyMiB"] for row in runs]
            check(all(valid_number(x) and x > 0 for x in peaks + steady) and
                  all(x >= y for x, y in zip(peaks, steady)), "bad RSS")
            result = output[name][side] = dict(peakMiB=max(peaks), medianPeakMiB=median(peaks),
                                                steadyMiB=median(steady), operations={})
            if "attempts" in runs[0]:
                key = "launchMs" if name.startswith("solo") else "ttfrMs"
                check(all(type(x["attempts"]) is int and x["attempts"] > 0 and valid_number(x[key])
                          for x in runs), "bad readiness data")
                result[key] = median(x[key] for x in runs)
            for m in kinds:
                values = series(runs, m)
                pooled = flatten(values)
                summary = result["operations"][m] = dict(n=len(pooled), **quantiles(pooled),
                    maxMs=max(pooled) / 1000, firstMs=[a[0] / 1000 for a in values],
                    trials=[quantiles(a) for a in values])
                if name in ("cold", "warm") and m in NAV:
                    summary["firstAtPosition"] = quantiles(flatten([a[:11] for a in values]))
                    summary["repeated"] = quantiles(flatten([a[11:] for a in values]))
    return output


def agreement(d):
    check(d["serialFields"] == list(FIELDS), "unexpected field order")
    output = {}
    for panel in PANELS:
        trials = d["serialChecks"][panel]
        check(len(trials) == 3 and all(len(a) == 100 for a in trials), "expected 300 caller replies")
        rows = flatten(trials)
        for r in rows:
            check(len(r) == len(FIELDS) and all(type(x) is int and x >= 0 for x in r) and
                  all(r[i] < 2 for i in (4,6,7,8,9,10)) and 0 < r[0] <= r[1] and
                  r[3] <= min(r[1], r[2]-r[4]) and r[6] == int(r[0] == r[1]), "invalid location totals")
        sums = dict(zip(FIELDS, map(sum, zip(*rows))))
        eq = sum(r[1] == r[2] == r[3] for r in rows)
        decl = sum(r[1] == r[3] and r[2] == r[3]+1 and r[4] == 1 for r in rows)
        sums.update(equalStarts=eq, onlyDeclaration=decl, other=len(rows)-eq-decl,
                    nativeOnly=sums["native"]-sums["shared"], currentOnly=sums["current"]-sums["shared"],
                    otherNativeOnly=sums["native"]-sums["shared"]-sums["missingDeclaration"],
                    gained=sums["current"]-sums["old"], changed=len(rows)-sums["sameAsOld"])
        check(all(trials[0][i][1] == trials[j][i][1] for j in (1, 2) for i in range(100)),
              "inconsistent current count")
        output[panel] = sums
    for cache in ("cold", "warm"):
        trials = d["burstChecks"][cache]
        check(len(trials) == 3 and all(0 <= row["changed"] <= row["matchesNative"] <= 100
                                      for row in trials), "bad burst numerator")
        output[cache] = {key: sum(row[key] for row in trials)
                         for key in ("changed", "matchesNative", "oldMatchesNative")}
    return output


def crosscheck(report, d):
    for name in IDS:
        for side in SIDES:
            rows = d["groups"][name][side]
            s = d["stats"][name][side]
            if name.startswith("solo"):
                v = report["referencesOnly"][PANELS[name[-1]]][side]
                check_stats(flatten(series(rows, "references")), v["references"])
                continue
            if name.startswith("serial"):
                v = report["serial"][PANELS[name[-1]]][side]
            else:
                v = report[name][side]
                check(v["ttfrTrials"] == [r["ttfrMs"] for r in rows] and
                      v["ttfrMs"] == s["ttfrMs"] and v["maxRssMiB"] == s["peakMiB"] and
                      v["peakRssMiB"] == s["medianPeakMiB"] and v["steadyRssMiB"] == s["steadyMiB"],
                      "burst memory or startup mismatch")
                for m in NAV:
                    samples = series(rows, m)
                    check_stats(flatten([a[:11] for a in samples]), v["byOccurrence"][m]["first"])
                    check_stats(flatten([a[11:] for a in samples]), v["byOccurrence"][m]["repeat"])
            for m in s["operations"]:
                check_stats(flatten(series(rows, m)), v["operations"][m])
            for m in NAV:
                check(v["trialP95Ms"][m] == [t["p95Ms"] for t in s["operations"][m]["trials"]],
                      "trial p95 mismatch")
    for panel, key in PANELS.items():
        v = report["serial"][key]["after"]
        a = d["agreement"][panel]
        check(v["matchingNative"] == dict(definition=300, references=a["sameAsNative"]) and
              v["matchingBaseline"] == dict(definition=300, references=a["sameAsOld"]) and
              v["referenceStartSets"] == dict(same=a["equalStarts"], onlyExtraNativeDeclaration=a["onlyDeclaration"],
                                               other=a["other"]), "serial matches do not reconcile")
        nav = v["agreement"]["references"]
        check((nav["expected"], nav["returned"], nav["matched"], nav["nativeExternal"], nav["scored"]) ==
              (a["native"], a["current"], a["shared"], a["nativeExternal"], 300), "serial start counts")
    for cache in ("cold", "warm"):
        check(report[cache]["after"]["matchingBaseline"] ==
              dict(definition=300, references=300-d["agreement"][cache]["changed"]), "burst baseline mismatch")


def collect(root, bench, expected, revision):
    report = read(root / "report.json")
    d = identities(report, expected, revision)
    plans, seen = {}, set()
    for panel, folder in PANELS.items():
        path = bench / "accuracy" / folder / "ts.json"
        check(sha(path.read_bytes()) == PLANS[panel], "query plan changed")
        plans[panel] = read(path)["queries"]
        seen.update(point(q) for q in plans[panel])
    check(len(seen) == 200, "caller samples overlap")
    additions, proofs = set(), {}
    for panel, qs in plans.items():
        serial(root, panel, qs, report, d, additions, proofs)
    d["distinctAddedRanges"] = len(additions)
    d["addedRangesSha256"] = sha(serialise(sorted(additions)))
    cold = burst(root, "cold", report, d, plans["A"], proofs)
    warm = burst(root, "warm", report, d, plans["A"], proofs)
    check(warm == cold and len(cold) == 11, "burst answers changed across restarts")
    d["changedBurstSlots"] = sorted(k for k, pair in cold.items() if pair[0] != pair[1])
    for cache in ("cold", "warm"):
        check(d["changedBurstSlots"] == report[cache]["after"].get("verifiedReferenceGainsAtQueryIndices", []),
              "changed burst indices mismatch")
    d["stats"] = stats(d)
    d["agreement"] = agreement(d)
    crosscheck(report, d)
    seal(d)
    return d


def fmt(t):
    return f"{t:,.1f}"


def pair(row):
    return " / ".join(fmt(row[k]) for k in ("p95Ms", "p99Ms"))


def table(output, names, rows):
    def emit(row):
        check(len(row) == len(names), "wrong table width")
        output.append("| " + " | ".join(str(x) for x in row) + " |")
    emit(names)
    emit(["---", "---"] + ["---:"] * (len(names)-2))
    for row in rows:
        emit(row)
    output.append("")


def groups(d):
    for name in IDS:
        for side, label in LABELS.items():
            yield name, side, label, d["stats"][name][side], d["groups"][name][side]


def gap(value, control):
    return f"{100*(value/control-1):+.1f}%" if control > 0 else "n/a"


def main_table(d, out):
    table(out, ["Workload", "Method", *[x+" P95 / P99" for x in LABELS.values()]],
          [[TITLES[k], op.title(), *[pair(d["stats"][k][b]["operations"][op]) for b in SIDES]]
           for k in IDS for op in NAV if op in d["stats"][k]["after"]["operations"]])


def format_triplet(values):
    return " / ".join(fmt(x) for x in values)


def differences(d):
    totals = {k: sum(d["agreement"][s][k] for s in PANELS)
              for k in ("sameAsNative", "other", "onlyDeclaration", "changed", "otherNativeOnly",
                        "currentCaller", "missingDeclaration")}
    return totals


def comparison(d, current):
    def wins(control, p):
        def latency(k, b):
            return d["stats"][k][b]["operations"]["references"][p]
        return sum(latency(k, "after") < latency(k, control) for k in IDS)
    return (f"Across six reference workloads, {current} had lower P95 than 0.28.0 in "
            f"{wins('before','p95Ms')}/6 and lower P99 in {wins('before','p99Ms')}/6. "
            f"Against native, the corresponding counts were {wins('native','p95Ms')}/6 and "
            f"{wins('native','p99Ms')}/6. The workloads reuse the same workspace and some queries.")


def markdown(d):
    current = LABELS["after"]
    total = differences(d)
    out = [f"# TypeScript navigation on VS Code · {current}", "",
           "[Reproduce or verify](README.md) · [Idle memory](README.md#idle-memory) · [Range comparison](#what-matched)", "",
           "Three trials per server and workload. Each latency cell pools individual requests from three "
           "fresh processes. P95 and P99 use nearest rank in milliseconds. Lower is faster. "
           "Native means typescript-language-server 6.1.0 with TypeScript 5.9.3.", "",
           "The 0.28.0 and native controls come from earlier runs of this workload on the same host. "
           "The new build ran separately. Trials match by plan and order within a trace. "
           "Machine load and cache history can differ between runs. This is a single-workspace replay.", "",
           "## Navigation latency", "", comparison(d, current), ""]
    main_table(d, out)
    out.extend([
        "Each cell has 300 observations per method. Samples A and B contain 100 different cross-file "
        "caller positions each, with no overlap between the samples. Repetitions add timing observations, "
        "not new positions. The pooled P99 is observation 297 in sorted order, so the three longest waits "
        "can all exceed it.", "",
        "- **Refs only** starts a new server without a definition probe. Every lookup starts at a caller. "
        "The first lookup retries until its known caller appears. Retry waits of up to 300 ms each count "
        "toward that one observation. Every final reference reply must equal the same server’s paired "
        "reply at that slot and trial.",
        "- **Paired** runs a startup check, then looks up a definition and references in sequence at each caller. "
        "Each method has its own timer. Both serial profiles open files as needed without editing. "
        "One LSP uses on-demand indexing with the disk cache disabled. Ordinary request timers include "
        "normalization and sorting and exclude digest computation. The first references-only timer wraps "
        "the whole readiness loop, including digest computation.",
        "- **Burst** opens 20 files and makes 50 unsaved edits. It sends four definitions and four reference "
        "requests per batch, cycling through 11 positions per method. Definitions start at callers and references at "
        "declarations. Times include queueing through receipt of the full reply frame. A second phase covers "
        "document and workspace symbols. Memory includes both phases.",
        "- **Cold** uses fresh application state. **Warm** starts new processes against the preceding state. "
        "Both keep the installed toolchains, dependencies and OS page cache.", "",
        "### Reference latency differences", "",
        f"Percentage change for {current} relative to each control. Positive means a longer wait.", "",
    ])
    delta_rows = []
    for k in IDS:
        current_refs = d["stats"][k]["after"]["operations"]["references"]
        delta_rows.append([TITLES[k], "References"] + [
            gap(current_refs[f], d["stats"][k][b]["operations"]["references"][f])
            for b in ("before", "native") for f in ("p95Ms", "p99Ms")])
    table(out, ["Workload", "Method", "P95 vs 0.28.0", "P99 vs 0.28.0", "P95 vs native", "P99 vs native"],
          delta_rows)
    out.extend(["## First responses", "",
                "The three entries in each cell follow trial order. The launch clock begins before process "
                "startup. The reference clock starts at the first request, after opening the caller. Both "
                "end at the first verified reference answer. The number of attempts includes the successful one.", ""])
    table(out, ["Sample", "Server", "From launch, ms", "From request, ms", "Attempts"],
          [[name[-1], label, format_triplet(x["launchMs"] for x in runs),
            format_triplet(s["operations"]["references"]["firstMs"]),
            " / ".join(str(x["attempts"]) for x in runs)] for name, _, label, s, runs in groups(d)
           if name.startswith("solo")])
    out.extend(["Paired serial first calls at the first caller, in trial order. These times begin after "
                "the startup definition check. The first reference follows the timed definition.", ""])
    table(out, ["Sample", "Server", "First definition, ms", "First references, ms"],
          [[name[-1], label, *[format_triplet(s["operations"][m]["firstMs"]) for m in NAV]]
           for name, _, label, s, _ in groups(d) if name.startswith("serial")])
    out.extend(["The burst startup clock runs from initialization to a verified definition, including any "
                "startup polling. First-use and repeat P95 / P99 describe the navigation phase separately. "
                "Per cell, 33 first visits cover each of 11 positions in each trial. The remaining 267 are "
                "repeat visits. Startup can already have touched one position. With 33 observations P99 is the maximum.", ""])
    table(out, ["Start", "Server", "Startup median", "First def", "Repeat def", "First refs", "Repeat refs"],
          [[TITLES[k], label, fmt(s["ttfrMs"]), *[pair(s["operations"][m][field])
            for m in NAV for field in ("firstAtPosition", "repeated")]]
           for k, _, label, s, _ in groups(d) if k in ("cold", "warm")])
    out.extend(["<details>", "<summary>Reference P95 / P99 by individual trial, in milliseconds</summary>", ""])
    table(out, ["Workload", "Server", "Trial 1", "Trial 2", "Trial 3"],
          [[TITLES[k], label, *[pair(x) for x in s["operations"]["references"]["trials"]]]
           for k, _, label, s, _ in groups(d)])
    out.extend(["</details>", "", "## Memory and other operations", "",
                "RSS in MiB sums the server process tree at each sample, counting each PID once. "
                "The first three values are the sampled maximum in each trial. The last column is the median "
                "of three settled values, each a median over two seconds after two idle seconds. The sampling "
                "target is 75 ms for serial runs and 50 ms for bursts. Short spikes can be missed, shared pages "
                "can be counted more than once, and these peaks are observations rather than enforced memory limits.", ""])
    table(out, ["Workload", "Server", "Peak 1", "Peak 2", "Peak 3", "Median settled"],
          [[TITLES[k], label, *[fmt(x["peakMiB"]) for x in runs], fmt(s["steadyMiB"])]
           for k, _, label, s, runs in groups(d)])
    out.extend(["Burst controls in milliseconds, P95 / P99. Each server and start has 300 document-symbol "
                "requests, 300 workspace searches and 150 edit-to-outline observations. Search checks the expected "
                "name and file. Edit timing ends when the new outline symbol appears. These controls do not "
                "establish whole-response equality.", ""])
    table(out, ["Start", "Server", "Document symbols", "Workspace search", "Edit visibility"],
          [[TITLES[k], label, *[pair(s["operations"][m]) for m in OPS[2:]]]
           for k, _, label, s, _ in groups(d) if k in ("cold", "warm")])
    out.extend(["## What matched", "",
                "All timed navigation replies were valid and nonempty. Startup retries are recorded separately. "
                "Serial definitions and burst definitions each matched the planned target and both controls "
                "in all 600 calls. A burst reference must contain a known caller. Serial reference replies "
                "are tested against another process of the same server and separately against native.", "",
                "The table compares 300 reference replies per row. Each comparison uses the sorted local "
                "range digest (repository-relative path and both UTF-16 endpoints) and the counts of results, "
                "duplicates, malformed entries and external hits. An external count cannot identify an external location. "
                "The independent profile repeats the paired comparison and is counted only once below.", ""])
    table(out, ["Workload", "Replies", "Same as 0.28.0", "Same as native", "Verified expansions"],
          [[TITLES[k], 300, 300-v["changed"], v.get("sameAsNative", v.get("matchesNative")), v["changed"]]
           for k, v in d["agreement"].items() if k in TITLES] +
          [[TITLES["serial"+p], 300, a["sameAsOld"], a["sameAsNative"], a["changed"]]
           for p in PANELS for a in [d["agreement"][p]]])
    out.extend([
        f"Across the two paired samples, {total['changed']} changed replies retained every measured "
        f"0.28.0 range and added {d['distinctAddedRanges']:,} distinct local ranges confirmed by native. "
        "For each change, reconstructing all ranges with the identifier’s UTF-16 width had to reproduce "
        "all three observed local range digests. Changed burst replies also had to agree with native "
        "at the declaration and with both One LSP digests from the corresponding serial evidence. "
        "Changed burst plan indices (zero-based) were " +
        (", ".join(map(str, d["changedBurstSlots"])) or "none") + ".", "",
        "### Remaining serial differences", "",
        "Counts below compare repository-local starts within each query and trial. Repeated locations "
        "across replies are counted repeatedly. The columns for matched starts and native-only starts "
        "use native as a comparator. They do not establish an independent ground truth.", ""])
    table(out, ["Sample", "Replies", "0.28.0 starts", f"{current} starts", "Native starts", "Shared",
                "New build only", "Native only", "Native external"],
          [[p, 300, *[f"{v[f]:,}" for f in ("old", "current", "native", "shared", "currentOnly",
                                          "nativeOnly", "nativeExternal")]]
           for p in PANELS for v in [d["agreement"][p]]])
    table(out, ["Sample", "Replies", "Same starts", "Only extra declaration in native", "Other differences",
                "Native-only declaration starts", "Other native-only starts"],
          [[p, 300, *[v[f] for f in ("equalStarts", "onlyDeclaration", "other", "missingDeclaration",
                                   "otherNativeOnly")]] for p in PANELS for v in [d["agreement"][p]]])
    out.extend([f"All three servers receive reference queries with `includeDeclaration: false`. Only "
                f"{total['sameAsNative']}/600 paired reference replies match native under the full check. "
                f"In {total['onlyDeclaration']}/600, the local start sets differ only by the planned declaration "
                f"appearing in native. {total['other']}/600 have other start-set differences. "
                "The next table counts queries whose own caller appears in the result. Aggregate overlap can be dominated by large result sets.", ""])
    table(out, ["Sample", "Server", "Caller present / 300", "Varying reference slots / 100"],
          [[p, label, d["agreement"][p][field], len(d["varyingReferenceSlots"][p][b])]
           for p in PANELS for (b,label),field in zip(LABELS.items(),FIELDS[-3:])])
    out.extend(["## Recheck the figures", "",
                f"The [numerical record](result.json) covers Linux x86-64, Python {d['python']}, "
                f"and [VS Code at {VSCODE[:10]}](https://github.com/microsoft/vscode/tree/{VSCODE}). "
                "The 0.28.0 control, new build, input file sets, query plans and burst workload are identified "
                "by SHA-256. The native control is identified by its reported versions.", "",
                f"- 0.28.0 executable `{RELEASE}`",
                f"- {current} executable `{d['currentSha256']}`"])
    if d["revision"]:
        out.append(f"- Source revision supplied for the new executable `{d['revision']}`")
    out.extend(["", "The replay scripts set Go parallelism to four. The [performance protocol](../../../performance/README.md#typescript-navigation-regression) "
                "describes the trace and comparison commands. Use three trials for each profile and both "
                "[A](../../../accuracy/plans/ts.json) and [B](../../../accuracy/second/ts.json). "
                "Run the [comparison](../../../performance/compare_navigation.py) with `--verify-gains`, plus "
                "one paired and one independent folder per trial.", "",
                "In `result.json`, `groups` stores three ordered trials per server. Each `us` array holds individual "
                "request times in integer microseconds. Pool a method’s three arrays and take the sorted element "
                "at one-based rank `ceil(p × n / 100)`, then divide by 1,000 for milliseconds. "
                "`serialChecks` rows follow the two frozen plans in each trial. `serialFields` names their "
                "columns. The payload checksum covers the compact sorted-key JSON without its own checksum field. "
                "A value of 1 in a flag column means the condition held. `burstChecks` stores per-trial "
                "agreement counts. This compact record supports numeric review. Independently verifying actual "
                "response ranges and RSS samples requires the original traces or a fresh replay.", ""])
    return "\n".join(out)


def payload_hash(d):
    fields = {k: v for k, v in d.items() if k != "payloadSha256"}
    return sha(json.dumps(fields, sort_keys=True, separators=(",", ":"), allow_nan=False).encode())


def seal(d):
    d["payloadSha256"] = payload_hash(d)


def verify(d):
    schema(d)
    check(d["payloadSha256"] == payload_hash(d), "record payload changed")
    check(d["stats"] == stats(d) and d["agreement"] == agreement(d),
          "recomputed numbers differ from the saved summary")
    check(all(not d["varyingReferenceSlots"][p]["after"] for p in PANELS), "unstable candidate")
    check(re.fullmatch(r"[0-9a-f]{64}", d["addedRangesSha256"]) and
          0 <= d["distinctAddedRanges"] <= sum(d["agreement"][p]["gained"] for p in PANELS),
          "invalid range evidence")
    for k in ("cold", "warm"):
        n = sum(j % 11 in d["changedBurstSlots"] for j in range(100))
        check(all(row["changed"] == n for row in d["burstChecks"][k]), "burst index totals")
    check(all(type(x) is int and 0 <= x < 11 for x in d["changedBurstSlots"]), "burst indices")


def render(d):
    verify(d)
    return {"result.json": serialise(d)+b"\n", "REPORT.md": markdown(d).encode()}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("root", nargs="?", type=Path, help="packed replay folder with report.json")
    p.add_argument("--out", type=Path, help="output directory")
    p.add_argument("--bench", type=Path, help="repository bench directory")
    p.add_argument("--sha256", help="independently recorded 0.29.0 executable SHA-256")
    p.add_argument("--revision", help="optional complete source revision supplied by the release owner")
    p.add_argument("--check", type=Path, help="offline verification of result.json and adjacent REPORT.md")
    a = p.parse_args()
    if a.check:
        if any([a.root, a.out, a.bench, a.sha256, a.revision]):
            p.error("--check accepts no other arguments")
        record = read(a.check)
        expected = render(record)
        for key in ("result.json", "REPORT.md"):
            check((a.check.parent/key).read_bytes() == expected[key], f"file differs: {key}")
        print("Verified numeric summaries and report text from compact evidence.")
        return
    if not (a.root and a.bench and a.out and a.sha256):
        p.error("need root, --bench, --out and --sha256")
    check(a.root.resolve() != a.out.resolve(), "output must be separate from raw inputs")
    d = collect(a.root, a.bench, a.sha256, a.revision)
    files = render(d)
    a.out.mkdir(parents=True, exist_ok=True)
    for name, data in files.items():
        (a.out / name).write_bytes(data)
        print(name, len(data), sha(data))


if __name__ == "__main__":
    main()
