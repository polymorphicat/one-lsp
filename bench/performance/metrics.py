"""Unfiltered latency counters and synchronous, process-tree RSS sampling."""
import math
import statistics
import threading
from collections import Counter
from time import monotonic

import psutil

METHODS = ("definition", "references", "documentSymbol", "workspaceSymbol", "edit")


def milliseconds(seconds):
    return round(1000 * seconds, 3)


def percentiles(samples):
    ordered = sorted(samples)
    return {f"p{p}Ms": ordered[math.ceil(p * len(ordered) / 100) - 1] if ordered else None
            for p in (50, 95, 99)}


def counts(rows):
    statuses = Counter(r["status"] for r in rows)
    ok = [r["ms"] for r in rows if r["status"] in ("valid", "empty", "miss")]
    valid = [r["ms"] for r in rows if r["status"] == "valid"]
    return {
        "n": len(rows), "responses": len(ok), "valid": len(valid),
        "empty": statuses["empty"], "miss": statuses["miss"],
        "errors": statuses["error"], "timeouts": statuses["timeout"],
        **percentiles(ok), "validLatency": percentiles(valid),
    }


def operations(events):
    return {method: counts([r for r in events if r["method"] == method]) for method in METHODS}


class Memory:
    """Time series of simultaneous sums, never a sum of independent maxima."""
    def __init__(self, start, period=0.05):
        self.start = start
        self.period = period
        self.parents = []
        self.samples = []
        self.stop = threading.Event()
        self.thread = threading.Thread(target=self.watch, daemon=True)

    def add(self, pid):
        self.parents.append(psutil.Process(pid))

    def sample(self):
        now = monotonic()
        roots = list(self.parents)
        processes = {}
        alive = 0
        for root in roots:
            try:
                if root.is_running() and root.status() != psutil.STATUS_ZOMBIE:
                    alive += 1
                    processes[root.pid] = root
                    for child in root.children(recursive=True):
                        processes[child.pid] = child
            except psutil.Error:
                pass
        rss = count = 0
        for proc in processes.values():
            try:
                rss += proc.memory_info().rss
                count += 1
            except psutil.Error:
                pass
        if roots:
            self.samples.append({"atMs": milliseconds(now - self.start), "rssMiB": round(rss / 2**20, 3),
                                 "processes": count, "roots": alive})

    def watch(self):
        while not self.stop.is_set():
            start = monotonic()
            self.sample()
            self.stop.wait(max(0.0, self.period - (monotonic() - start)))

    def finish(self, settled, end):
        self.stop.set()
        self.thread.join()
        points = self.samples
        window = [milliseconds(at - self.start) for at in (settled, end)]
        steady = [s["rssMiB"] for s in points if window[0] <= s["atMs"] < window[1]
                  and s["roots"] == len(self.parents)]
        return {
            "peakRssMiB": max((s["rssMiB"] for s in points), default=None),
            "peakProcesses": max((s["processes"] for s in points), default=None),
            "steadyRssMiB": round(statistics.median(steady), 3) if steady else None,
            "steadySamples": len(steady), "steadyWindowMs": window,
            "samples": len(points), "sampleTargetMs": milliseconds(self.period),
        }
