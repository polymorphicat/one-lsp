#!/usr/bin/env python3
"""Compare cold and warm LSP processes under a pinned editing and navigation load."""
import argparse
import asyncio
import gzip
import hashlib
import json
import signal
import tempfile
from pathlib import Path
from time import monotonic

from metrics import Memory, milliseconds, operations
from workload import BENCH, PROJECTS, Trace, prepare
from accuracy.run import describe
from probes import save
from transport import Server


def options():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--sources", type=Path, required=True)
    cli.add_argument("--plans", type=Path, default=BENCH / "accuracy" / "plans")
    cli.add_argument("--one-lsp", type=Path)
    cli.add_argument("--out", type=Path, required=True)
    cli.add_argument("--projects", nargs="+", choices=PROJECTS, default=list(PROJECTS))
    cli.add_argument("--mode", choices=("single", "mixed", "both"), default="single")
    cli.add_argument("--side", choices=("one", "native", "both"), default="both")
    cli.add_argument("--cold-only", action="store_true")
    cli.add_argument("--files", type=int, default=20)
    cli.add_argument("--edits", type=int, default=50)
    cli.add_argument("--requests", type=int, default=100, help="requests per operation")
    cli.add_argument("--concurrency", type=int, default=8)
    cli.add_argument("--startup-timeout", type=float, default=180)
    cli.add_argument("--edit-timeout", type=float, default=5)
    cli.add_argument("--timeout", type=float, default=90)
    args = cli.parse_args()
    if args.side != "native" and not args.one_lsp:
        cli.error("supply --one-lsp for One LSP measurements")
    if len(args.projects) != len(set(args.projects)):
        cli.error("projects must be distinct")
    if args.files < 2 or (args.mode != "single" and not 2 <= len(args.projects) <= args.files // 2):
        cli.error("open at least two files per project and select at least two projects for mixed runs")
    for key, value in vars(args).items():
        if type(value) in (int, float) and not 0 < value < float("inf"):
            cli.error(key + " must be positive and finite")
    args.sources = args.sources.resolve()
    if args.one_lsp:
        args.one_lsp = args.one_lsp.resolve()
    return args


def latency(trace, initial):
    if any(ms is None for ms in trace.ttfr.values()):
        return None
    origin = min(reply.start for reply in initial.values())
    return max(round(ms + milliseconds(initial[k].start - origin), 3)
               for k, ms in trace.ttfr.items())


async def launch(args, keys, side, state, servers, memory):
    roots = {k: args.sources / k for k in keys}
    command = ([str(args.one_lsp), "--stdio"] if side == "one"
               else PROJECTS[keys[0]]["native"])
    server = await Server.launch(command, roots, state / keys[0])
    for k in keys:
        servers[k] = server
    memory.add(server.process.pid)


async def initialize(args, trace, keys, side, initial):
    node = trace.servers[keys[0]]
    profiles = {k: PROJECTS[k] for k in keys}
    reply = await node.initialize(profiles, side == "one", args.startup_timeout)
    initial.update(dict.fromkeys(keys, reply))
    if reply.error is None:
        await asyncio.gather(*(trace.first(k, reply) for k in keys))


async def one_cache(server):
    reply = await server.request("oneLsp/status", {}, 10)
    cache = (reply.result or {}).get("cache", {})
    if not cache:
        return None
    result = {k: cache[k] for k in ("enabled", "writes", "errors", "diskBytes", "restoreMs")
              if type(cache.get(k)) in (int, bool)}
    files = cache.get("files", {})
    result["files"] = {k: files[k] for k in ("hits", "misses") if type(files.get(k)) is int}
    return result


async def run_group(args, plan, group, side, cache, state, versions):
    keys = list(plan["inputs"])
    groups = [keys] if side == "one" else [[k] for k in keys]
    initial, nodes = {}, {}
    start = monotonic()
    memory = Memory(start)
    trace = Trace(args, plan, nodes, start, side)
    memory.thread.start()
    try:
        for subset in groups:
            await launch(args, subset, side, state, nodes, memory)
        await asyncio.gather(*(initialize(args, trace, g, side, initial) for g in groups))
        failure = None
        if any(r.error is not None for r in initial.values()):
            failure = "initialization"
        else:
            await trace.run()
        # Exclude shutdown and the optional status request from measured RSS.
        await asyncio.sleep(2)
        settled = monotonic()
        await asyncio.sleep(2)
        end = monotonic()
        memory_stats = memory.finish(settled, end)
        if not all(node.process.returncode is None for node in nodes.values()):
            failure = "exit"
        counters = None
        if side == "one" and not failure:
            counters = await one_cache(nodes[keys[0]])
    finally:
        if not memory.stop.is_set():
            memory.stop.set()
            memory.thread.join()
        await asyncio.gather(*(server.close() for server in set(nodes.values())))

    summary = {
        "group": group, "side": side, "cache": cache, "projects": keys, "failure": failure,
        "inputs": plan["inputs"], "servers": versions, "indexCache": counters,
        "planSha256": hashlib.sha256(json.dumps(plan, sort_keys=True).encode()).hexdigest(),
        "ttfrMs": latency(trace, initial), "ttfrByProjectMs": trace.ttfr,
        "textSync": {k: getattr(node, "sync", None) for k, node in nodes.items()},
        "firstAttempts": {k: sum(e["method"] == "first" and e["project"] == k for e in trace.events)
                          for k in keys},
        "openFiles": len(trace.opened), "durationMs": milliseconds(end - start),
        **memory_stats,
        "settings": {k: vars(args)[k] for k in ("files", "edits", "requests", "concurrency",
                                               "startup_timeout", "timeout", "edit_timeout")},
        "operations": operations(trace.events),
    }
    return {
        "summary": summary, "plan": plan,
        "initialize": {k: {"atMs": milliseconds(r.start - start),
                           "ms": milliseconds(r.end - r.start), "error": r.error}
                       for k, r in initial.items()},
        "events": trace.events, "memory": memory.samples,
    }


def write(out, result):
    summary = result["summary"]
    name = "-".join(summary[k] for k in ("group", "side", "cache"))
    path = out / "raw" / (name + ".json.gz")
    path.parent.mkdir(parents=True, exist_ok=True)
    data = json.dumps(result, separators=(",", ":"), ensure_ascii=False).encode()
    temp = path.with_suffix(".tmp")
    temp.write_bytes(gzip.compress(data, mtime=0))
    temp.replace(path)
    save(out / "summary" / (name + ".json"), summary)
    print(name, "TTFR", summary["ttfrMs"], "ms peak", summary["peakRssMiB"],
          "MiB steady", summary["steadyRssMiB"], "MiB", flush=True)


async def main(args):
    loop = asyncio.get_running_loop()
    for sig in (signal.SIGTERM, signal.SIGINT):
        loop.add_signal_handler(sig, asyncio.current_task().cancel)
    groups = [] if args.mode == "mixed" else [[key] for key in args.projects]
    if args.mode != "single":
        groups.append(args.projects)
    sides = ["one", "native"] if args.side == "both" else [args.side]
    cache_modes = ["cold"] if args.cold_only else ["cold", "warm"]
    failed = False
    for keys in groups:
        group = keys[0] if len(keys) == 1 else "mixed-" + "-".join(keys)
        plan = prepare(args.sources, keys, args.plans, args.files)
        for side in sides:
            versions = ({"one": describe(keys[0], args.one_lsp)} if side == "one"
                        else {k: describe(k, None) for k in keys})
            with tempfile.TemporaryDirectory(prefix="lsp-perf-") as work:
                for cache in cache_modes:
                    print("Starting", group, side, cache, flush=True)
                    result = await run_group(args, plan, group, side, cache, Path(work), versions)
                    write(args.out, result)
                    failed |= bool(result["summary"]["failure"])
    return int(failed)


if __name__ == "__main__":
    raise SystemExit(asyncio.run(main(options())))
