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


def check_answers(baseline, run, label, exact, native=False):
    for (key, expected), (request, answer) in zip(baseline, navigation(run), strict=True):
        require(key == request, f"{label}: request mismatch at {key}")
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


def compare(root, trials):
    versions = {}
    anchor = load(root / "1", "before", "cold", versions)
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
                check_answers(baseline, run, label, exact, native=build == "native")
                runs.append(run)
            stats = aggregate(runs)
            stats["matchingBaseline"] = exact
            stats["byOccurrence"] = {op: split(runs, op) for op in METHODS}
            stats["medianDurationMs"] = center([r["summary"]["durationMs"] for r in runs])
            stats["trialP95Ms"] = {op: [r["summary"]["operations"][op]["p95Ms"] for r in runs]
                                   for op in METHODS}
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

    def ranges(row):
        require(not any(row.get(k) for k in ("duplicates", "malformed", "external", "error")),
                "cannot validate reference changes with ambiguous or external ranges")
        # Only use a uniform identifier width if the complete sorted list
        # reproduces the digest taken from the actual response. Aliases and
        # variable-length highlights that do not round-trip fail closed.
        items = [(path, line, col, line, col + width) for path, line, col in row["locations"]]
        require(sorted(set(items)) == items and range_digest(items) == row["rangesSha256"],
                "cannot reproduce observed UTF-16 reference ranges")
        return set(items)

    old, current, control = map(ranges, (before, after, native))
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
    parser.add_argument("--verify-gains", action="store_true",
                        help="also accept serial reference supersets proven by native range digests")
    args = parser.parse_args()
    if args.trials < 1:
        parser.error("expected a positive trial count")
    if args.verify_gains and not args.serial:
        parser.error("--verify-gains requires --serial")
    report = compare(args.root, args.trials)
    if args.serial:
        report["serial"] = compare_serial(args.serial[0], report["builds"],
                                          verify_gains=args.verify_gains, repeats=args.serial[1:])
    print(json.dumps(report, indent=2))
