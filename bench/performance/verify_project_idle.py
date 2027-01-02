"""Check process-wide TypeScript project retention across real idle intervals."""
import argparse
from hashlib import sha256
import json
from pathlib import Path
import time

import psutil
from workload import BENCH
from accuracy.run import describe, validate
from probes import point, range_digest, session

PROJECT = "typescriptReferenceProject"


def sample(client, timeout):
    status = client.ask("oneLsp/status", {"includeMemory": True}, timeout)
    if client.last_error or not status:
        raise ValueError("could not observe One LSP")
    mem = status["processMemory"]
    process = psutil.Process(client.proc.pid)
    if process.children(recursive=True):
        raise ValueError("unexpected helper process")
    return {"project": status.get(PROJECT), "rssBytes": process.memory_info().rss,
            "liveBytes": mem["goLastGCLiveBytes"], "gcCycles": mem["gcCycles"],
            "reclaiming": mem.get("typescriptReclaiming", False)}


def idle_interval(client, active, timeout):
    """Status requests must neither extend the lease nor force a GC."""
    start = time.monotonic()
    ttl = active["project"]["idleSeconds"]
    expired = None
    while time.monotonic() - start < ttl + 10:
        time.sleep(0.3)
        now = sample(client, timeout)
        if now["project"] is not None:
            continue
        elapsed = time.monotonic() - start
        if expired is None:
            expired = elapsed
        # RSS can cross the halfway mark while the runtime is still releasing
        # pages. The service exposes the coalesced timer and the full sweep.
        if now["reclaiming"]:
            continue
        if now["gcCycles"] > active["gcCycles"] and now["rssBytes"] < active["rssBytes"] / 2:
            if not ttl - 2 <= expired <= ttl + 5:
                raise ValueError("unexpected project lifetime")
            return {"expiredSeconds": round(expired, 3), "reclaimedSeconds": round(elapsed, 3), **now}
    raise ValueError("idle project, live heap or resident set did not fall within the deadline")


def cycle(client, query, timeout):
    caller = point(client.root, query)
    client.open(caller)
    initial = sample(client, timeout)
    if initial["project"] is not None:
        raise ValueError("opening a document alone installed a project")
    prior = None
    for _ in range(2):
        result = client.request("references", caller, timeout, include_ranges=True)
        if not result.get("ranges") or any(result.get(k) for k in ("external", "malformed", "error", "duplicates")):
            raise ValueError("invalid navigation result")
        if prior and prior != result["ranges"]:
            raise ValueError("unstable reference ranges")
        prior = result["ranges"]
    client.release(caller)
    active = sample(client, timeout)
    p = active["project"]
    if not p or p["hits"] < 1 or p["trigger"] != "references" or not 0 < p["goSoftLimitBytes"] <= 2**31:
        raise ValueError("expected a bounded project retained across the unchanged close")
    return {"rangeSha256": range_digest(prior), "count": len(prior), "start": initial, "active": active,
            "idle": idle_interval(client, active, timeout)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--one-lsp", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--rounds", type=int, default=3)
    parser.add_argument("--timeout", type=int, default=140)
    args = parser.parse_args()
    if args.rounds < 3:
        parser.error("at least three rounds are needed to test reacquisition")
    root = (args.sources / "ts").resolve()
    raw = (BENCH / "accuracy/plans/ts.json").read_bytes()
    plan = json.loads(raw)
    query = plan["queries"][0]
    if query["symbol"] != "toString":
        raise ValueError("expected the pinned high-fanout first query")
    rounds = []
    report = {"planSha256": sha256(raw).hexdigest(), "sourceSha256": validate(root, "ts", plan),
              "server": describe("ts", args.one_lsp), "rounds": rounds}
    with session(root, "ts", args.out / "logs", args.one_lsp, startup_probe=False) as client:
        for i in range(args.rounds):
            result = cycle(client, query, args.timeout)
            rounds.append(result)
            print(i + 1, result["count"], result["active"]["rssBytes"], result["idle"]["rssBytes"], flush=True)
    (args.out / "idle.json").write_text(json.dumps(report, indent=2) + "\n")
    if len({s["rangeSha256"] for s in rounds}) != 1:
        raise ValueError("references differed after reclamation")
    if max(r["idle"]["liveBytes"] for r in rounds[1:]) > rounds[0]["idle"]["liveBytes"] + 32 * 2**20:
        raise ValueError("post-GC live heap grew by more than 32 MiB across cycles")


if __name__ == "__main__":
    main()
