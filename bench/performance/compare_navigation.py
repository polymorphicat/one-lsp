"""Check paired TypeScript replays and split first lookups from repeats."""
import argparse
import json
from pathlib import Path
import re
import sys

BENCH = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(BENCH))
from accuracy.probes import range_digest
from accuracy.score import summarize
from accuracy.verification import exact as exact_definition
from analysis import aggregate, center, digest, read, require, validate_trace
from performance.metrics import counts
from projects import PROJECTS


METHODS = ("definition", "references")
BUILDS = ("before", "after", "native")
TOOLS = read(BENCH / "tools.lock.json")


def navigation(trace):
    """Preserve request order. Equal counts alone cannot establish equality."""
    for event in trace["events"]:
        if event["method"] not in METHODS:
            continue
        require(event["status"] == "valid" and not event["malformed"], "invalid navigation result")
        require(re.fullmatch("[0-9a-f]{64}", event.get("rangesSha256", "")),
                "missing full range digest, rerun with the updated harness")
        key = (event["method"], event["index"], event["batch"])
        answer = tuple(event[field] for field in
                       ("results", "external", "duplicates", "malformed", "rangesSha256"))
        yield key, answer


def checked_burst_changes(before, after, native, serial):
    """Authorize only a fixed change with full matching serial range evidence.

    The burst trace stores hashes. Serial queries include sorted locations
    but run at the caller instead of the declaration. Require *both* local
    hashes to round-trip against that evidence and the entire new answer
    to match the independent native declaration query.
    """
    plan = read(BENCH / "accuracy/plans/ts.json")["queries"]
    rows = [read(serial / "plans" / build / "raw" /
                 ("ts-native.json.gz" if build == "native" else "ts-one.json.gz"))["replies"]
            for build in BUILDS]
    allowed = {}
    for (key, old), (request, current), (control, expected) in zip(
            navigation(before), navigation(after), navigation(native), strict=True):
        require(key == request == control, "misaligned reference evidence")
        if current == old:
            continue
        require(key[0] == "references" and current == expected, "unexpected burst answer change")
        index = key[1]
        query = before["plan"]["queries"]["ts"][index]
        require(query in plan, "no serial proof for changed burst query")
        if index not in allowed:
            slot = plan.index(query)
            proof = [side[slot]["references"] for side in rows]
            verified_reference_gain(query, *proof)
            for observed, answer in zip((old, current), proof[:2], strict=True):
                require(observed == (len(answer["locations"]), 0, 0, 0, answer["rangesSha256"]),
                        "serial ranges differ from burst")
            allowed[index] = (old, current)
        require(allowed[index] == (old, current), "inconsistent burst gain")
    return allowed


def check_answers(baseline, run, label, exact, native=False, gains=None):
    for (key, expected), (request, answer) in zip(baseline, navigation(run), strict=True):
        require(key == request, f"{label}: request mismatch at {key}")
        gain = (gains or {}).get(key[1]) if key[0] == "references" else None
        if gain is not None:
            require((expected, answer) == gain, f"{label}: unstable reference gain at {key}")
        else:
            require(native or answer == expected, f"{label}: changed answer at {key}")
        exact[key[0]] += int(answer == expected)


def split(traces, method):
    first, repeat = [], []
    for trace in traces:
        seen = set()
        for event in trace["events"]:
            if event["method"] == method:
                (repeat if event["index"] in seen else first).append(event)
                seen.add(event["index"])
    return {"first": counts(first), "repeat": counts(repeat)}


def load(folder, build, cache, versions):
    side = "native" if build == "native" else "one"
    name = f"ts-{side}-{cache}"
    trace = read(folder / build / "raw" / (name + ".json.gz"))
    row = trace["summary"]
    source = trace["plan"]["inputs"]["ts"]
    require(source["repo"] == PROJECTS["ts"]["repo"] and
            source["revision"] == PROJECTS["ts"]["revision"], "unexpected source")
    require(source["planSha256"] == digest((BENCH / "accuracy/plans/ts.json").read_bytes()),
            "unexpected query plan")
    expected = versions.setdefault(build, row["servers"])
    require(row["servers"] == expected, f"{folder.name} {build} {cache}: inconsistent server")
    if side == "native":
        require(expected["ts"]["tsc"] == "Version " + TOOLS["typescript"], "unexpected TypeScript version")
        meta = {"tools": {"native": {"ts": TOOLS["native"]["ts"][1]}}}
    else:
        meta = expected
    validate_trace(row, trace, meta, {"ts": {**source, "externalQueries": []}}, "ts", side, cache)
    return trace


def compare(root, trials, *, serial_evidence=None):
    versions = {}
    anchor = load(root / "1", "before", "cold", versions)
    gains = None
    if serial_evidence is not None:
        gains = checked_burst_changes(anchor, load(root / "1", "after", "cold", versions),
                                      load(root / "1", "native", "cold", versions), serial_evidence)
    baseline = list(navigation(anchor))
    result = {"inputs": anchor["plan"]["inputs"], "trials": trials, "builds": versions}
    for cache in ("cold", "warm"):
        result[cache] = {}
        for build in BUILDS:
            runs, exact = [], dict.fromkeys(METHODS, 0)
            for number in range(1, trials + 1):
                run = load(root / str(number), build, cache, versions)
                label = f"{build} {cache} trial {number}"
                row = run["summary"]
                require(run["plan"] == anchor["plan"] and row["settings"] == anchor["summary"]["settings"],
                        f"{label}: workload mismatch")
                check_answers(baseline, run, label, exact, native=build == "native",
                              gains=gains if build != "before" else None)
                runs.append(run)
            stats = aggregate(runs)
            stats["matchingBaseline"] = exact
            stats["byOccurrence"] = {op: split(runs, op) for op in METHODS}
            stats["medianDurationMs"] = center([r["summary"]["durationMs"] for r in runs])
            stats["trialP95Ms"] = {op: [r["summary"]["operations"][op]["p95Ms"] for r in runs]
                                   for op in METHODS}
            if gains and build == "after":
                stats["verifiedReferenceGainsAtQueryIndices"] = sorted(gains)
            result[cache][build] = stats
    check_servers(versions)
    return result


def check_servers(versions):
    require(versions["before"]["one"]["sha256"] != versions["after"]["one"]["sha256"],
            "before and after refer to the same executable")
    for name, version in versions.items():
        server = version["ts" if name == "native" else "one"]
        require(server["platform"] == versions["before"]["one"]["platform"], "platform mismatch")


def serial_answers(run, n):
    """Preserve result identity and keep each timing bound to its plan position."""
    require(len(run["replies"]) == len(run["requestMs"]) == n, "incomplete serial replay")
    for replies, times in zip(run["replies"], run["requestMs"], strict=True):
        for op in METHODS:
            row, ms = replies[op], times[op]
            require(type(ms) in (int, float) and 0 <= ms < float("inf"), "invalid serial timing")
            require(not row.get("error") and not row.get("malformed"), "invalid serial reply")
            require(re.fullmatch("[0-9a-f]{64}", row.get("rangesSha256", "")), "missing serial digest")
            yield op, row, ms


def reference_start_sets(queries, local, native):
    """Explain whole-reply disagreements without changing any precision or recall scores."""
    totals = dict.fromkeys(("same", "onlyExtraNativeDeclaration", "other"), 0)
    for query, ours, theirs in zip(queries, local, native, strict=True):
        decl = query["definition"]
        target = decl["path"], decl["line"], decl["character"]
        left = set(map(tuple, ours["references"]["locations"]))
        right = set(map(tuple, theirs["references"]["locations"]))
        if left == right:
            totals["same"] += 1
        elif right == left | {target}:
            totals["onlyExtraNativeDeclaration"] += 1
        else:
            totals["other"] += 1
    return totals


def verified_reference_gain(query, before, after, native):
    """Verify a strict superset, including both endpoints of every retained and added range."""
    width = len(query["symbol"].encode("utf-16-le")) // 2
    require(width > 0, "missing identifier")

    def ranges(row, *, control=False):
        # normalized() reports external targets separately and hashes only
        # repository ranges. A native SDK hit can never validate a new site.
        require((control or not row.get("external")) and
                not any(row.get(k) for k in ("duplicates", "malformed", "error")),
                "cannot validate reference changes with ambiguous or external ranges")
        # Only use a uniform identifier width if the complete sorted list
        # reproduces the digest taken from the actual response. Aliases and
        # variable-length highlights that do not round-trip fail closed.
        items = [(path, line, col, line, col + width) for path, line, col in row["locations"]]
        require(sorted(set(items)) == items and range_digest(items) == row["rangesSha256"],
                "cannot reproduce observed UTF-16 reference ranges")
        return set(items)

    old, current, control = ranges(before), ranges(after), ranges(native, control=True)
    require(old < current, "reference dropped or moved")
    require(current - old <= control, "new reference is absent from native ranges")
    return sorted(current - old)


def pool_serial(traces, count):
    """Concatenate paired requests, checking boundaries before pooling."""
    combined = None
    fields = ("server", "planSha256", "sourceSha256", "timeout")
    for trial in traces:
        require(len(trial["replies"]) == len(trial["requestMs"]) == count,
                "incomplete serial trial")
        if combined is None:
            combined = {**trial, "replies": [], "requestMs": []}
        require(all(combined[k] == trial[k] for k in fields), "serial trial identity changed")
        combined["replies"].extend(trial["replies"])
        combined["requestMs"].extend(trial["requestMs"])
    require(combined is not None, "no serial trials")
    return combined


def unstable_queries(replies, positions):
    """List changed plan slots once, including any change of a range end."""
    require(positions > 0 and replies and len(replies) % positions == 0,
            "incomplete serial positions")
    return {
        op: [i for i in range(positions)
             if any(replies[i][op] != replies[j][op]
                    for j in range(i + positions, len(replies), positions))]
        for op in METHODS
    }


def only_reference_samples(run, paired, queries):
    """Require the exact same answer at every position without a definition warm-up."""
    require(run.get("profile") == "references-only" and "startupAnchor" not in run["server"],
            "not an independent references trace")
    require({**run["server"], "startupAnchor": True} == paired["server"]
            and all(run[k] == paired[k] for k in ("planSha256", "sourceSha256", "timeout")),
            "independent and paired trace identities differ")
    require(len(run["requestMs"]) == len(run["replies"]) == len(paired["replies"]) == len(queries) > 0,
            "incomplete independent trace")
    samples = []
    for i, (answer, timing, pair) in enumerate(zip(run["replies"], run["requestMs"], paired["replies"], strict=True)):
        require(set(answer) == set(timing) == {"references"}, "unexpected method in independent trace")
        row, ms = answer["references"], timing["references"]
        require(row == pair["references"] and row["locations"] and not row.get("error")
                and not row.get("malformed") and not row.get("duplicates"),
                f"independent references differ from paired result at query {i}")
        require(type(ms) in (int, float) and 0 <= ms < float("inf"), "invalid independent timing")
        samples.append({"ms": ms, "status": "valid"})
    attempts = run["firstAttempts"]
    require(attempts and all(a["ready"] is False for a in attempts[:-1]) and attempts[-1]["ready"] is True,
            "invalid reference readiness sequence")
    anchor = [queries[0][k] for k in ("path", "line", "character")]
    first = run["replies"][0]["references"]["locations"]
    require(anchor in first and attempts[-1]["sites"] == len(first), "first reference did not return its caller")
    require(all(0 <= a["ms"] < float("inf") for a in attempts)
            and sum(a["ms"] for a in attempts) <= samples[0]["ms"] + len(attempts) * 0.001
            and samples[0]["ms"] <= run["firstReplyFromLaunchMs"] < float("inf"), "missing startup time")
    return samples


def compare_references_only(roots, pairs):
    require(len(roots) == len(pairs) == len({p.resolve() for p in roots}),
            "supply one independent trace folder per paired serial trial")
    result = {}
    for sample in ("plans", "second"):
        queries = read(BENCH / "accuracy" / sample / "ts.json")["queries"]
        result[sample] = {}
        for build in BUILDS:
            key = "ts-native" if build == "native" else "ts-one"
            samples, trials = [], []
            for folder, paired in zip(roots, pairs, strict=True):
                subdir = folder / sample / build / "references-only"
                raw = Path("raw") / (key + ".json.gz")
                run = read(subdir / raw)
                rows = only_reference_samples(run, read(paired / sample / build / raw), queries)
                rss = read(subdir / "memory" / (key + ".json"))
                require(rss["server"] == run["server"] and rss["planSha256"] == run["planSha256"]
                        and rss["samples"] and rss["steadySamples"], "missing or mismatched RSS")
                trials.append({"launchMs": run["firstReplyFromLaunchMs"], "attempts": len(run["firstAttempts"]),
                               "firstMs": rows[0]["ms"], "p95Ms": counts(rows)["p95Ms"],
                               "peakMiB": rss["peakRssMiB"], "steadyMiB": rss["steadyRssMiB"]})
                samples.extend(rows)
            result[sample][build] = {"trials": trials, "references": counts(samples)}
    return result


def compare_serial(root, builds, *, verify_gains=False, repeats=()):
    roots = [root, *repeats]
    require(len({p.resolve() for p in roots}) == len(roots), "duplicate serial folder")
    result = {}
    for sample in ("plans", "second"):
        path = BENCH / "accuracy" / sample / "ts.json"
        plan = read(path)
        positions = len(plan["queries"])
        plan["queries"] *= len(roots)
        n = len(plan["queries"])
        anchor, baseline = None, None
        runs, changed = {}, []
        result[sample] = {}
        for build in BUILDS:
            side = "native" if build == "native" else "one"
            run = pool_serial((read(folder / sample / build / "raw" / f"ts-{side}.json.gz")
                               for folder in roots), positions)
            require(run["planSha256"] == digest(path.read_bytes()), "unexpected serial plan")
            expected = builds[build]["ts" if side == "native" else "one"]
            require(run["server"] == {**expected, "startupAnchor": True}, "unverified serial server")
            require(all(exact_definition(r["definition"], q["definition"])
                        for r, q in zip(run["replies"], plan["queries"], strict=True)),
                    f"{build}/{sample}: serial definition differs from planned target")
            runs[build] = run
            identity = (run["sourceSha256"], run["timeout"])
            if anchor is None:
                anchor = identity
                baseline = [row for _, row, _ in serial_answers(run, n)]
            require(anchor == identity, "serial inputs differ")
            samples = {op: [] for op in METHODS}
            exact = dict.fromkeys(METHODS, 0)
            for index, (old, (op, row, ms)) in enumerate(zip(baseline, serial_answers(run, n), strict=True)):
                if build == "after" and old != row:
                    slot = index // len(METHODS)
                    require(verify_gains and op == "references", f"{sample} {op} at {slot}: answer changed")
                    changed.append(slot)
                exact[op] += int(old == row)
                samples[op].append({"ms": ms, "status": "valid" if row["locations"] else "empty"})
            result[sample][build] = {
                "matchingBaseline": exact,
                "unstableQueries": unstable_queries(run["replies"], positions),
                "operations": {op: counts(rows) for op, rows in samples.items()},
                "trialP95Ms": {
                    op: [counts(rows[i:i+positions])["p95Ms"] for i in range(0, n, positions)]
                    for op, rows in samples.items()
                },
            }
        after = result[sample]["after"]
        require(not any(after["unstableQueries"].values()),
                f"{sample}: candidate answers differ across serial trials: {after['unstableQueries']}")
        after["matchingNative"] = {
            op: sum(a[op] == b[op] for a, b in zip(runs["after"]["replies"],
                                                    runs["native"]["replies"], strict=True))
            for op in METHODS
        }
        after["agreement"] = summarize(plan, runs["native"], runs["after"])
        after["referenceStartSets"] = reference_start_sets(
            plan["queries"], runs["after"]["replies"], runs["native"]["replies"])
        if verify_gains:
            after["nativeExternalReferencesAtChangedQueries"] = sum(
                runs["native"]["replies"][i]["references"].get("external", 0) for i in changed)
            after["verifiedReferenceGains"] = [
                {"trial": 1 + i // positions, "index": i % positions, "added": verified_reference_gain(
                    plan["queries"][i], *(runs[build]["replies"][i]["references"]
                                          for build in ("before", "after", "native")))}
                for i in changed
            ]
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path, help="trial folders 1, 2, 3 with before, after, native traces")
    parser.add_argument("--trials", type=int, default=3)
    parser.add_argument("--serial", type=Path, action="append",
                        help="check plans and second, repeat in trial order to pool individual requests")
    parser.add_argument("--references-only", type=Path, action="append",
                        help="verify paired answers and pool independent runs, one per --serial")
    parser.add_argument("--verify-gains", action="store_true",
                        help="also accept reference supersets proven by serial and native range digests")
    args = parser.parse_args()
    if args.trials < 1:
        parser.error("expected a positive trial count")
    if args.verify_gains and not args.serial:
        parser.error("--verify-gains requires --serial")
    report = compare(args.root, args.trials,
                     serial_evidence=args.serial[0] if args.verify_gains else None)
    if args.serial:
        report["serial"] = compare_serial(args.serial[0], report["builds"],
                                          verify_gains=args.verify_gains, repeats=args.serial[1:])
    if args.references_only:
        if not args.serial or len(args.serial) != len(args.references_only):
            parser.error("supply one --references-only per --serial")
        report["referencesOnly"] = compare_references_only(args.references_only, args.serial)
    print(json.dumps(report, indent=2))
