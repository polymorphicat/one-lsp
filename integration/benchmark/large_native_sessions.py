"""Replay large_session --overlap with one native server per client/language."""

import argparse
import contextlib
import json
import threading
import time
from pathlib import Path

import psutil

from bench import Client, matches, now
from large import CASES, NATIVE, changed, diagnostic, initialize, inputs, opened
from large_session import query, require


def measure(roots):
    """Take a simultaneous sample, not the sum of historical server peaks."""
    seen, by_root = set(), {}
    for name, root in roots:
        total = 0
        try:
            for proc in [root, *root.children(recursive=True)]:
                if proc.pid in seen:
                    continue
                try:
                    total += proc.memory_info().rss
                    seen.add(proc.pid)
                except psutil.Error:
                    continue
        except psutil.Error:
            pass
        by_root[name] = total
    return {"rssBytes": sum(by_root.values()), "processes": len(seen), "byRoot": by_root}


class Group:
    def __init__(self):
        self.roots = []
        self.phase = "start"
        self.peak = {"rssBytes": 0}
        self.count = 0
        self.stop = threading.Event()

    def record(self, phase, row):
        self.count = max(self.count, row["processes"])
        if row["rssBytes"] > self.peak["rssBytes"]:
            self.peak = dict(row, phase=phase)

    def run(self):
        while not self.stop.is_set():
            phase = self.phase
            row = measure(self.roots.copy())
            self.record(phase, row)
            self.stop.wait(0.02)


def navigate(client, case, data):
    original, _, declaration, use, decl = data
    lang = case["language"]
    info = initialize(client, lang, "native", "native")
    opened(client, use, lang, original)
    deadline = now() + 90
    while not query(client, use, decl):
        require(now() < deadline, f"{lang} definition missed")
        time.sleep(0.4)
    params = {**decl, "context": {"includeDeclaration": False}}
    # typescript-language-server requires an open declaration. Mirror it on
    # the One LSP side with large_session.py --open-ts-declaration.
    open_decl = lang == "typescript"
    if open_decl:
        opened(client, decl, lang, declaration)
    refs = client.ask("textDocument/references", params, 240)
    require(matches(refs, use), f"{lang} references missed")
    return {"revision": case["revision"], "references": len(refs), "openedDeclaration": open_decl,
            "pull": info["capabilities"].get("diagnosticProvider") not in (False, None)}


def run(sources, out):
    out.mkdir(parents=True, exist_ok=False)
    group = Group()
    clients, checks, stages = {}, {}, {}
    data = {k: inputs(sources / k, CASES[k]) for k in ("java", "ts", "go")}

    def mark(label):
        row = measure(group.roots)
        stages[label] = row
        print(label, round(row["rssBytes"] / 2**20, 2), row["processes"], flush=True)

    with contextlib.ExitStack() as stack:
        thread = threading.Thread(target=group.run, daemon=True)
        thread.start()
        try:
            for name, key in [("a-java", "java"), ("a-ts", "ts"), ("b-ts", "ts"), ("b-go", "go")]:
                group.phase = name
                cmd = [s.replace("{state}", str(out / name)) for s in NATIVE[CASES[key]["language"]]]
                log = stack.enter_context((out / (name + ".log")).open("wb"))
                c = clients[name] = Client(cmd, sources / key, log)
                stack.callback(c.close)
                group.roots.append((name, c.sample.process))
                checks[name] = navigate(c, CASES[key], data[key])
                mark(name)

            group.phase = "edit"
            _, mutant, _, use, _ = data["ts"]
            changed(clients["a-ts"], use, 2, mutant)
            broken = diagnostic(clients["a-ts"], use, checks["a-ts"]["pull"], 2, 60, True)
            clean = diagnostic(clients["b-ts"], use, checks["b-ts"]["pull"], 1, 60, False)
            require(broken and broken["types"] and clean and not clean["lineErrors"], "TS diagnostics")
            require(all(c.proc.poll() is None for c in clients.values()), "server exited")
            mark("both")
        finally:
            group.stop.set()
            thread.join()
        # Include explicit phase checkpoints between periodic samples.
        for phase, row in stages.items():
            group.record(phase, row)
        result = {"checks": checks, "peak": group.peak, "maxProcesses": group.count,
                  "stages": stages, "aEdit": broken, "bOriginal": clean}
        (out / "native.json").write_text(json.dumps(result, indent=2) + "\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--sources", type=Path, required=True, help="large_setup.py --native output")
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    run(args.sources.resolve(), args.out.resolve())
