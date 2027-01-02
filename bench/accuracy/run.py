"""Replay pinned queries against native servers and One LSP, then recompute agreement."""
import argparse
import gzip
import hashlib
import json
from pathlib import Path
import platform
import signal
import subprocess
import time

from probes import HERE, PROJECTS, point, range_digest, save, session
from score import metric as agreement, summarize
from performance.metrics import Memory, milliseconds


def version(command):
    return subprocess.check_output(command, text=True, timeout=30).strip().splitlines()[0]


def describe(key, binary):
    data = {"platform": [platform.system(), platform.machine()], "python": platform.python_version()}
    if binary:
        data["version"] = version([str(binary.resolve()), "--version"])
        with binary.open("rb") as source:
            sha = hashlib.sha256()
            for chunk in iter(lambda: source.read(1024 * 1024), b""):
                sha.update(chunk)
            data["sha256"] = sha.hexdigest()
    else:
        data["version"] = version(PROJECTS[key]["version"])
        if key == "ts":
            data["tsc"] = version(["tsc", "--version"])
    return data


def validate(root, key, plan):
    if any(plan[k] != PROJECTS[key][k] for k in ("revision", "repo", "language")):
        raise ValueError(f"unexpected {key} source revision in query plan")
    if not plan["queries"] or len(plan["queries"]) != plan["requested"]:
        raise ValueError("incomplete query plan")
    definitions = set()
    digests = {}
    for query in plan["queries"]:
        definition = query["definition"]
        loc = (definition["path"], definition["line"], definition["character"])
        if loc in definitions or query["path"] == definition["path"]:
            raise ValueError("duplicate or same-file target")
        definitions.add(loc)
        for item in (query, definition):
            path = (root / item["path"]).resolve()
            if not path.is_relative_to(root) or item["path"] != path.relative_to(root).as_posix():
                raise ValueError("expected a canonical repository-relative path")
            data = path.read_bytes()
            digests[item["path"]] = hashlib.sha256(data).hexdigest()
            line = data.decode("utf-8").split("\n")[item["line"]].encode("utf-16-le")
            suffix = line[2 * item["character"]:].decode("utf-16-le")
            if item is query and not suffix.startswith(query["symbol"]):
                raise ValueError(f'{key} caller does not match pinned symbol {query["symbol"]}')
    return hashlib.sha256(json.dumps(digests, sort_keys=True).encode()).hexdigest()


def pair(client, target, timeout, timings=None, *, references_only=False):
    """Measure synchronous request through validation, including empty replies."""
    methods = ("references",) if references_only else ("definition", "references")
    if timings is None:
        return {method: client.request(method, target, timeout) for method in methods}
    row, elapsed = {}, {}
    for method in methods:
        start = time.monotonic()
        row[method] = client.request(method, target, timeout, include_ranges=True)
        elapsed[method] = milliseconds(time.monotonic() - start)
    timings.append(elapsed)
    for result in row.values():
        if "ranges" in result:
            result["rangesSha256"] = range_digest(result.pop("ranges"))
    return row


def first_references(client, query, target, limit, result):
    """Measure readiness using only the first reference query, retries included."""
    anchor = tuple(query[key] for key in ("path", "line", "character"))
    attempts = result["firstAttempts"] = []
    start = time.monotonic()
    deadline = start + limit
    while True:
        durations = []
        row = pair(client, target, max(0.01, deadline - time.monotonic()), durations, references_only=True)
        reply = row["references"]
        ready = anchor in reply["locations"]
        attempts.append({"ms": durations[0]["references"], "sites": len(reply["locations"]), "ready": ready})
        now = time.monotonic()
        if ready or reply.get("error") or reply.get("malformed") or now >= deadline:
            result["requestMs"].append({"references": milliseconds(now - start)})
            return row
        time.sleep(min(0.30, deadline - now))


def replay(args, key, plan, digest, binary):
    side = "one" if binary else "native"
    root = (args.sources / key).resolve()
    result = {"planSha256": digest, "sourceSha256": validate(root, key, plan),
              "timeout": args.timeout, "server": describe(key, binary), "replies": []}
    references_only = getattr(args, "references_only", False)
    if references_only:
        result["profile"] = "references-only"
    if references_only or getattr(args, "timings", False):
        result["requestMs"] = []
    if getattr(args, "lua_path", False):
        config = HERE / "config" / "luals-path.json"
        result["configSha256"] = hashlib.sha256(config.read_bytes()).hexdigest()
        result["profile"] = "strict-lua-path"
        PROJECTS["lua"]["native"] = ["lua-language-server", "--configpath=" + str(config)]
    print(f"{key} {side}: {result['server']['version']}", flush=True)
    memory = Memory(time.monotonic(), period=0.075) if args.rss else None
    started = time.monotonic()
    with session(root, key, args.out / "logs", binary, memory=memory, startup_probe=not references_only) as client:
        if not references_only:
            result["server"]["startupAnchor"] = client.startup_anchor
        for index, query in enumerate(plan["queries"], 1):
            target = point(root, query)
            client.open(target)
            if references_only and index == 1:
                row = first_references(client, query, target, args.timeout, result)
                result["firstReplyFromLaunchMs"] = milliseconds(time.monotonic() - started)
            else:
                row = pair(client, target, args.timeout, result.get("requestMs"), references_only=references_only)
            result["replies"].append(row)
            if index % 10 == 0:
                unit = "references" if references_only else "pairs"
                print(f"{key} {side}: {index} {unit}", flush=True)
        if memory is not None:
            elapsed = time.monotonic() - memory.start
            time.sleep(2)
            settled = time.monotonic()
            time.sleep(2)
            stats = memory.finish(settled, time.monotonic())
            stats.update(elapsedSeconds=round(elapsed, 3), planSha256=digest, server=result["server"])
            print(key, side, stats["peakRssMiB"], stats["steadyRssMiB"], stats["elapsedSeconds"], flush=True)
            save(args.out / "memory" / f"{key}-{side}.json", {**stats, "memory": memory.samples})
    if result.get("profile") == "strict-lua-path":
        from lua_modules import module_evidence
        from verification import strict_module_paths
        indices = strict_module_paths(plan["queries"], result["replies"])
        result["evidence"] = [module_evidence(root, plan["queries"][i]) for i in indices]
    path = args.out / "raw" / f"{key}-{side}.json.gz"
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(gzip.compress(json.dumps(result, separators=(",", ":")).encode(), mtime=0))


def score(args, key, plan, digest):
    def load(side):
        path = args.out / "raw" / f"{key}-{side}.json.gz"
        data = json.loads(gzip.decompress(path.read_bytes()))
        if data["planSha256"] != digest:
            raise ValueError(f"stale {key} {side} reply log")
        return data

    native, one = load("native"), load("one")
    if getattr(args, "references_only", False):
        if any(d.get("profile") != "references-only" for d in (native, one)):
            raise ValueError("expected isolated reference runs")
        if any(native[k] != one[k] for k in ("timeout", "sourceSha256")):
            raise ValueError("mismatched reference inputs")
        summary = {
            "references": agreement(plan, native["replies"], one["replies"], "references"),
            "otherFileReferences": agreement(plan, native["replies"], one["replies"], "references", True),
        }
    else:
        summary = summarize(plan, native, one)
    save(args.out / "summary" / f"{key}.json", summary)
    for metric in ("definition", "references", "otherFileReferences"):
        if metric not in summary:
            continue
        row = summary[metric]
        print(f"{key} {metric} n={row['scored']} precision={row['precision']} recall={row['recall']}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sources", type=Path)
    parser.add_argument("--one-lsp", type=Path)
    parser.add_argument("--plans", type=Path, default=HERE / "plans")
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--lua-path", action="store_true", help="supplemental LuaLS replay with strict module paths")
    parser.add_argument("--references-only", action="store_true",
                        help="time references with no startup or paired definition requests in OUT/references-only")
    parser.add_argument("--timings", action="store_true", help="record serial wall times next to each pair of replies")
    parser.add_argument("--rss", action="store_true", help="sample server trees every 75 ms and include a 4s idle window")
    parser.add_argument("--timeout", type=float, default=90, help="seconds per request")
    parser.add_argument("--projects", nargs="+", choices=PROJECTS, default=list(PROJECTS))
    parser.add_argument("--side", choices=("both", "native", "one", "score"), default="both")
    args = parser.parse_args()
    if args.references_only:
        if args.lua_path:
            parser.error("--references-only cannot be combined with the Lua path control")
        args.out /= "references-only"
    if args.lua_path and (args.side != "native" or args.projects != ["lua"]):
        parser.error("--lua-path requires --projects lua --side native and a dedicated --out")
    if args.side != "score" and not args.sources:
        parser.error("--sources is required for replay")
    if args.side in ("both", "one") and not args.one_lsp:
        parser.error("--one-lsp is required for One LSP replay")
    for key in args.projects:
        data = (args.plans / f"{key}.json").read_bytes()
        digest = hashlib.sha256(data).hexdigest()
        plan = json.loads(data)
        if args.side in ("both", "native"):
            replay(args, key, plan, digest, None)
        if args.side in ("both", "one"):
            replay(args, key, plan, digest, args.one_lsp)
        if args.side in ("both", "score"):
            score(args, key, plan, digest)


if __name__ == "__main__":
    # Let Client.close reap the server on an outer timeout.
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    main()
