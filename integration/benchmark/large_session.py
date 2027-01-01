"""Exercise shared indexes and real client disconnects in an isolated One LSP service."""
import argparse
import json
import os
import queue
import socket
import subprocess
import threading
import time
from pathlib import Path
from types import SimpleNamespace

from bench import Client, Sample, elapsed, frames, matches, now
from large import (CASES, budget, changed, declaration, diagnostic, flags_for, initialize,
                   inputs, jump, open_body, opened, state)


def require(condition, message):
    if not condition:
        raise AssertionError(message)


class Session(Client):
    """Use the stdio benchmark's framing and request handling on a private Unix socket."""

    def __init__(self, endpoint, root, lang, extra_roots=(), languages=None, *, flags=None):
        self.start = now()
        self.root = root
        self.folder = {"uri": root.as_uri(), "name": root.name}
        self.latest = {}
        self.messages = queue.Queue()
        self.serial = 0
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.connect(str(endpoint))
        self.proc = SimpleNamespace(stdin=self.sock.makefile("wb"), stdout=self.sock.makefile("rb"))
        self.reader = threading.Thread(target=frames, args=(self.proc.stdout, self.messages), daemon=True)
        self.reader.start()
        info = initialize(self, lang, "one", "onDemand", languages, extra_roots, flags=flags)
        self.pid = info["serverInfo"]["pid"]

    def close(self, abrupt=False):
        try:
            if not abrupt:
                self.ask("shutdown", None, 15)
                self.send(method="exit", params=None)
        finally:
            self.sock.shutdown(socket.SHUT_WR)
            self.reader.join(10)
            self.proc.stdin.close()
            self.proc.stdout.close()
            self.sock.close()
        require(not self.reader.is_alive(), "socket did not close")


def query(client, point, expected, decl=None):
    if decl is None:
        return jump(client, point, expected)
    return (jump(client, point, expected, evidence=[])
            and jump(client, point, decl, "declaration", evidence=[]))


def overlap(observer, endpoint, roots, proc, open_ts_declaration=False, observe=None):
    """A opens Kafka and VS Code, B opens VS Code and Kubernetes."""
    data = {key: inputs(roots / key, CASES[key]) for key in ("java", "ts", "go")}
    result = {"project": "overlap", "openedTSDeclaration": open_ts_declaration, "references": []}

    def connect(left, right):
        langs = [CASES[key]["language"] for key in (left, right)]
        client = Session(endpoint, roots / left, langs[0], [roots / right], langs)
        require(client.pid == observer.pid == proc.pid, "unexpected daemon PID")
        for key in (left, right):
            original, _, declaration, use, decl = data[key]
            opened(client, use, CASES[key]["language"], original)
            require(query(client, use, decl), key + " failed definition")
            if open_ts_declaration and key == "ts":
                opened(client, decl, CASES[key]["language"], declaration)
            refs = client.ask("textDocument/references", {**decl, "context": {"includeDeclaration": False}}, 240)
            require(matches(refs, use), key + " failed references")
            result["references"].append([key, len(refs)])
            print("overlap", left, right, key, state(client)["sharedIndex"], flush=True)
        return client

    a = connect("java", "ts")
    result["first"] = state(a)
    b = connect("ts", "go")
    result["both"] = state(b)
    shared = result["both"]["sharedIndex"]
    common = result["first"]["sharedIndex"]["sessionFiles"] + shared["sessionFiles"] - shared["residentFiles"]
    require(0 < common < shared["sessionFiles"] < shared["residentFiles"], "expected shared and private files")
    require(shared["reuseHits"] >= common, "missing reuse of the shared root")
    result["common"] = common
    if observe:
        both = result["bothMemory"] = observe()["current"]
        require(both["workspaceScans"]["multiSession"]["files"] == common, "wrong shared scan count")
        for session, client in [("aIndex", a), ("bIndex", b)]:
            report = client.ask("oneLsp/status", {"includeMemory": True})
            result[session] = {**{k: v for k, v in report["indexMemory"].items()
                                 if isinstance(v, dict) and v["files"]}, "goChecks": report["goCheckMemory"]}
    _, mutant, _, use, _ = data["ts"]
    changed(a, use, 2, mutant)
    require(diagnostic(a, use, True, 2, 90)["types"], "A missed its own edit")
    require(not diagnostic(b, use, True, 1, 90)["lineErrors"], "B saw A's edit")
    a.close(abrupt=True)
    time.sleep(1.7)
    result["survivor"] = state(b)
    left = result["survivor"]["sharedIndex"]
    require(left["residentFiles"] == left["sessionFiles"] == shared["sessionFiles"], "wrong files retained")
    for key in ("ts", "go"):
        require(query(b, *data[key][-2:]), key + " lost after A disconnected")
    result["afterQueries"] = state(b)
    require(result["survivor"]["cache"] == result["afterQueries"]["cache"], "survivor reloaded files")
    b.close()
    time.sleep(1.7)
    result["released"] = state(observer)
    require(result["released"]["sharedIndex"]["residentFiles"] == 0, "retained source leases")
    return result


def run_cycle(observer, endpoint, name, root, trial, edits, proc, cache):
    case = CASES["rs" if name == "sync" else name]
    lang = case["language"]
    data = inputs(root, case)
    original, mutant, _, use, target = data
    flags = flags_for(case, "configured")
    source, decl = declaration(root, case, data)
    header = decl if flags is not None else None
    start = now()
    a = Session(endpoint, root, lang, flags=flags)
    if header:
        open_body(a, case, data)
    opened(a, use, lang, original)
    require(query(a, use, target, header), name + " failed definition")
    result = {"project": name, "trial": trial, "firstMs": elapsed(start), "first": state(a)}
    print(name, trial, "first", result["firstMs"], flush=True)
    start = now()
    if header:
        opened(a, decl, lang, source)
    refs = a.ask("textDocument/references", {**decl, "context": {"includeDeclaration": False}}, 240)
    result["referencesMs"] = elapsed(start)
    require(matches(refs, use), name + " failed references")
    result["indexed"] = state(a)
    start = now()
    b = Session(endpoint, root, lang, flags=flags)
    if header:
        open_body(b, case, data)
    opened(b, use, lang, original)
    require(query(b, use, target, header), name + " second client failed")
    result["secondMs"] = elapsed(start)
    result["second"] = state(b)
    require(a.pid == b.pid == observer.pid == proc.pid, "multiple server PIDs")
    require(result["second"]["sharedIndex"]["reuseHits"] > 0, "no shared index hits")
    for version in range(2, edits + 2):
        bad = version % 2 == 0
        changed(a, use, version, mutant if bad else original)
        report = diagnostic(a, use, True, version, 90)
        require(report and (bool(report["types"]) if bad else not report["lineErrors"]),
                f"{name} failed edit v{version}")
        if version == 2:
            clean = diagnostic(b, use, True, 1, 90)
            require(clean and not clean["lineErrors"], "another client saw the unsaved edit")
    result["edits"] = edits
    result["both"] = state(b)
    result["abrupt"] = trial % 2 == 0
    a.close(abrupt=result["abrupt"])
    time.sleep(1.7)
    require(query(b, use, target, header), "remaining client lost navigation")
    result["survivor"] = state(b)
    b.close()
    time.sleep(1.7)
    result["released"] = state(observer)
    require(result["released"]["sharedIndex"]["residentFiles"] == 0, "retained source leases")
    result["cacheMiB"] = round(sum(f.stat().st_size for f in cache.glob("*") if f.is_file()) / 2**20, 2)
    print(name, trial, "indexed", result["indexed"]["rssMiB"], "secondMs", result["secondMs"],
          "retained", result["released"]["rssMiB"], "cache", result["cacheMiB"], flush=True)
    return result


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--one", required=True, type=Path)
    p.add_argument("--sources", required=True, type=Path)
    p.add_argument("--out", type=Path, required=True)
    p.add_argument("--rounds", type=int, default=3)
    p.add_argument("--edits", type=int, default=6)
    p.add_argument("--overlap", action="store_true", help="run the multi-root disconnect scenario once")
    p.add_argument("--open-ts-declaration", action="store_true", help="mirror native TS in --overlap")
    p.add_argument("--observe", action="store_true", help="toggle the optional daemon sampler")
    p.add_argument("--projects", nargs="+", default=["java", "ts", "go"], choices=list(CASES) + ["sync"])
    args = p.parse_args()
    out = args.out.resolve()
    home, cache = out / "home", out / "cache"
    endpoint = home / ".local/share/one-lsp/run/workspace.sock"
    if len(os.fsencode(endpoint)) >= 104:
        p.error("choose a shorter --out path for the Unix socket")
    if args.rounds < 1 or args.edits < 2:
        p.error("need at least one round and two edits")
    if args.open_ts_declaration and not args.overlap:
        p.error("--open-ts-declaration requires --overlap")
    out.mkdir(parents=True, exist_ok=False)
    home.mkdir(mode=0o700)
    watcher = out / "observer"
    watcher.mkdir()
    env = {**os.environ, "HOME": str(home), "ONE_LSP_INDEX_CACHE": str(cache)}

    def observe(*actions):
        report = subprocess.check_output([str(args.one.resolve()), "service", "memory", *actions],
                                         env=env, timeout=10)
        return json.loads(report)["memory"]

    with (out / "stderr.log").open("wb") as log, (out / "results.jsonl").open("x") as results:
        proc = subprocess.Popen([str(args.one.resolve()), "service", "run"], cwd=home,
                                env=env, stderr=log, start_new_session=True)
        sample = Sample(proc)
        thread = threading.Thread(target=sample.run, daemon=True)
        thread.start()
        stats = {}
        try:
            deadline = now() + 10
            while not endpoint.exists() and now() < deadline and proc.poll() is None:
                time.sleep(0.05)
            observer = Session(endpoint, watcher, "go")
            stats["empty"] = state(observer)
            if args.observe:
                require(observe("on")["enabled"], "sampling not enabled")
            start = now()
            if args.overlap:
                guard = SimpleNamespace(proc=proc, sample=sample, start=now())
                with budget(guard, stats):
                    result = overlap(observer, endpoint, args.sources.resolve(), proc, args.open_ts_declaration,
                                     observe if args.observe else None)
                print(json.dumps(result), file=results, flush=True)
            rounds = 0 if args.overlap else args.rounds
            for trial in range(1, rounds + 1):
                for name in args.projects:
                    guard = SimpleNamespace(proc=proc, sample=sample, start=now())
                    with budget(guard, stats):
                        result = run_cycle(observer, endpoint, name, args.sources.resolve() / name,
                                           trial, args.edits, proc, cache)
                    print(json.dumps(result), file=results, flush=True)
            stats["wallMs"] = elapsed(start)
            stats["cpuMs"] = round(sum(sample.cpu.values()) * 1000)
            observer.close()
            time.sleep(2)
            stats["allDisconnectedMiB"] = round(sample.process.memory_info().rss / 2**20, 2)
            if args.observe:
                stats["memory"] = observe("off")
                require(not stats["memory"]["enabled"], "sampling not disabled")
            require(sample.count == 1, "service spawned a child")
            stats["completed"] = True
        finally:
            sample.stop.set()
            thread.join(1)
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()
            stats["maxProcesses"] = sample.count
            stats["peakMiB"] = round(sample.peak / 2**20, 2)
            (out / "service.json").write_text(json.dumps(stats, indent=2) + "\n")


if __name__ == "__main__":
    main()
