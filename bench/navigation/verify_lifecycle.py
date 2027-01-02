#!/usr/bin/env python3
"""Verify saved index reuse, overlay isolation and short edit loops over LSP stdio."""
import argparse
import asyncio
from contextlib import asynccontextmanager
from hashlib import file_digest
import json
import os
from pathlib import Path
import platform
import re
import signal
from statistics import median
import sys
from tempfile import TemporaryDirectory

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation.contracts import MODES, edited_text
from navigation.replay import prepare
from navigation.sources import PROJECTS, prefix
from performance.transport import Server
from probes import normalized

LANGUAGES = ("ruby", "swift", "r", "sql", "powershell", "perl", "haskell", "julia", "elixir", "clojure")
MIB = 1 << 20


class Failure(Exception):
    """Only constant test labels and measured numbers may appear in a report."""


def require(condition, label):
    if not condition:
        raise Failure(label)


class Binding:
    """The reviewed definition and reverse edges at the fixture's mutation site."""

    def __init__(self, language):
        p = PROJECTS["source-" + language]
        self.project = p
        self.language = language
        self.call = p.mutation.at
        self.target, = next(q.targets for q in p.queries if q.method == "definition" and q.at == self.call)
        self.uses = next(q.targets for q in p.queries if q.method == "references" and q.at == self.target)
        self.caller = p.tokens[self.call][0]
        self.provider = p.tokens[self.target][0]
        require(p.languages == (language,) and self.caller != self.provider and "definition" in p.mutation.empty
                and self.call in self.uses and len(self.uses) > 1, "missing cross-file positive or negative oracle")
        self.mutant = edited_text(p, p.mutation)
        self.ranges = {}
        for tag in (self.target, *self.uses):
            file, row, col = p.tokens[tag]
            line = p.files[file].splitlines()[row]
            # The fixture pins 'Format' at the start of the full Format-Ink command.
            word = re.match(r"[A-Za-z_][\w-]*", line[len(prefix(line, col)):], re.ASCII)[0]
            self.ranges[tag] = (file, row, col, row, col + len(word))
            require(tag == self.call or file != self.caller or row != p.tokens[self.call][1],
                    "an additional same-line use needs a column adjustment")

    def span(self, tag, shift):
        file, line, start, end_line, end = self.ranges[tag]
        delta = shift if file == self.provider else 0
        return file, line + delta, start, end_line + delta, end

    def expected(self, edited, include):
        refs = [tag for tag in self.uses if not edited or tag != self.call]
        return [] if edited else [self.target], refs + ([self.target] if include else [])


def exact(root, reply, expected, method):
    if method == "references":
        require(reply is None or isinstance(reply, list)
                and all(isinstance(item, dict) and "uri" in item for item in reply),
                "invalid reference locations")
    answer = normalized(root, reply, include_ranges=True)
    require(not any(answer[k] for k in ("malformed", "external", "duplicates"))
            and answer["ranges"] == sorted(expected),
            f"{method} range mismatch (expected {len(expected)}, received {len(answer['ranges'])})")


def cache_counts(status, hits, misses, writes):
    cache = status["cache"]
    actual = (cache["files"]["hits"], cache["files"]["misses"], cache["writes"])
    require(cache["enabled"] is True and cache["errors"] == 0 and cache["diskBytes"] > 0,
            "cache disabled, empty or damaged")
    require(all(type(n) is int for n in actual), "invalid cache counters")
    require(actual == (hits, misses, writes), f"cache counters expected {(hits, misses, writes)}, received {actual}")
    return dict(hits=hits, misses=misses, writes=writes, diskBytes=cache["diskBytes"])


def memory_sample(status, language, count):
    index = status["indexMemory"][language]
    rss, estimated = status["memoryBytes"], index["estimatedBytes"]
    require(status["memoryKind"] == "rss" and status["processMemory"]["rssBytes"] == rss
            and type(rss) is int and rss > 0, "resident memory sample unavailable")
    require(status["coverage"] == "complete" and status["failed"] == 0
            and status["discovered"] == status["loaded"] == status["files"] == index["files"] == count
            and type(estimated) is int and estimated > 0, "invalid file count or language accounting")
    return {"rssBytes": rss, "indexBytes": estimated}


def check_memory(samples, limit):
    # Each pair restores the original call and then applies the negative edit.
    require(len(samples) >= 8, "need at least eight measured rounds")
    rss = [max(a["rssBytes"], b["rssBytes"]) for a, b in samples]
    width = len(rss) // 4
    drift = median(rss[-width:]) - median(rss[:width])
    peak = max(rss) - median(rss[:width])
    require(drift <= limit and peak <= 2 * limit, f"RSS growth limit exceeded (median {drift}, peak {peak} bytes)")
    for series in zip(*samples, strict=True):
        baseline = series[0]["indexBytes"]
        require(max(s["indexBytes"] for s in series) <= baseline + 1024, "language index grew across identical edits")
    return {"medianRssGrowthBytes": drift, "peakRssBytes": max(rss)}


class Workspace:
    def __init__(self, server, root, binding, row):
        self.server, self.root, self.binding, self.row = server, root, binding, row
        self.n = len(binding.project.files)

    async def ask(self, method, params):
        reply = await self.server.request(method, params, 10)
        if reply.error is not None:
            raise Failure(method + (" timeout" if reply.error == "timeout" else " failed"))
        return reply.result

    def doc(self, file, **fields):
        return {"textDocument": {"uri": (self.root / file).as_uri(), **fields}}

    def notify(self, method, file, **fields):
        params = self.doc(file, **fields)
        if method == "didChange":
            params["contentChanges"] = [{"text": params["textDocument"].pop("text")}]
        self.server.send(method="textDocument/" + method, params=params)

    async def initialize(self):
        mode = self.row["mode"]
        init = await self.ask("initialize", {
            "processId": os.getpid(), "rootUri": self.root.as_uri(), "workspaceFolders": self.server.folders,
            "capabilities": {"general": {"positionEncodings": ["utf-16"]}},
            "initializationOptions": {"languages": [self.binding.language], "indexMode": mode},
        })
        caps, version = init["capabilities"], init["serverInfo"]["version"]
        require(re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9.+-]+)?", version)
                and self.row.setdefault("version", version) == version, "server version mismatch")
        require(caps["experimental"]["indexMode"] == mode and caps["positionEncoding"] == "utf-16"
                and caps["textDocumentSync"]["change"] == 1 and caps["textDocumentSync"]["openClose"]
                and caps["textDocumentSync"]["save"] and caps["definitionProvider"] and caps["referencesProvider"]
                and caps["documentSymbolProvider"], "invalid workspace capabilities")
        self.server.send(method="initialized", params={})
        first = await self.ask("oneLsp/status", {})
        require(first["indexMode"] == mode and first["discovered"] == self.n
                and first["loaded"] == (0 if mode == "onDemand" else self.n), "incorrect initial discovery")
        # Force equal disk coverage, including noise and Package.swift, without opening an overlay.
        for file in self.binding.project.files:
            await self.ask("textDocument/documentSymbol", self.doc(file))

    async def status(self, counters, checkpoint=None, *, file=None, version=None):
        status = await self.ask("oneLsp/status", {"includeMemory": True, **(self.doc(file) if file else {})})
        require(status["pid"] == self.server.process.pid, "status belongs to another server")
        if file:
            states = ("pending",) if version is None else ("parsed", "partial")
            require(status["state"] in states and status.get("version") == version, "wrong open buffer state")
        sample = memory_sample(status, self.binding.language, self.n)
        observed = cache_counts(status, *counters)
        if checkpoint:
            self.row["checkpoints"][checkpoint] = {**observed, **sample}
        return sample

    async def verify(self, *, shift=0, edited=False, include=False):
        b = self.binding
        definitions, references = b.expected(edited, include)
        for method, tag, targets in (("definition", b.call, definitions), ("references", b.target, references)):
            file, line, col, *_ = b.span(tag, shift)
            params = {**self.doc(file), "position": {"line": line, "character": col}}
            if method == "references":
                params["context"] = {"includeDeclaration": include}
            reply = await self.ask("textDocument/" + method, params)
            exact(self.root, reply, [b.span(t, shift) for t in targets], method)
            self.row["verifiedRequests"] += 1
            if not targets:
                self.row["verifiedEmpty"] += 1


@asynccontextmanager
async def session(binary, root, state, binding, row):
    server = await Server.launch([str(binary), "--stdio"], {"project": root}, state)
    view = Workspace(server, root, binding, row)
    try:
        await view.initialize()
        yield view
        await view.ask("shutdown", None)
        server.send(method="exit", params=None)
        require(await asyncio.wait_for(server.process.wait(), 5) == 0, "unclean server exit")
        row["cleanExits"] += 1
    finally:
        # Server.close also terminates the private process group after cancellation.
        await asyncio.wait_for(server.close(), 5)


def unchanged(root, files):
    require(all((root / name).read_bytes() == source.encode() for name, source in files.items()),
            "server modified a saved file")


async def overlays(a, b, rounds, limit):
    binding = b.binding
    caller, provider = binding.caller, binding.provider
    files = binding.project.files
    warm = (b.n, 0, 0)
    b.row["stage"] = "dirty"
    for name in (caller, provider):
        b.notify("didOpen", name, languageId=binding.language, version=1, text=files[name])
    b.notify("didChange", provider, version=2, text="\n" + files[provider])
    await b.verify(shift=1, include=True)
    b.notify("didChange", caller, version=3, text=binding.mutant)
    b.notify("didChange", caller, version=2, text=files[caller])
    for name in (caller, provider):
        b.notify("didSave", name)  # The editor still differs from disk.
    await b.verify(shift=1, edited=True)
    await b.status(warm, "dirty", file=caller, version=3)
    await b.status(warm, file=provider, version=2)
    await a.verify(include=True)

    b.row["stage"] = "edits"
    samples = []
    b.row["memory"] = {"samples": samples}
    version = 3
    for i in range(rounds + 2):
        pair = []
        for edited in (False, True):
            version += 1
            b.notify("didChange", caller, version=version, text=binding.mutant if edited else files[caller])
            await b.verify(shift=1, edited=edited, include=bool(i % 2))
            pair.append(await b.status(warm, file=caller, version=version))
        if i >= 2:
            samples.append(pair)
    b.row["memory"].update(check_memory(samples, limit))
    b.row["stage"] = "discard"
    for name in (caller, provider):
        b.notify("didClose", name)
    await b.verify()
    after_close = (b.n + 2, 0, 0)
    await b.status(after_close, "discarded", file=caller)
    await b.status(after_close, file=provider)
    unchanged(b.root, files)


async def lifecycle(binary, temp, binding, row, rounds, limit):
    state, left, right = temp / "state", temp / "left", temp / "right"
    files = binding.project.files
    n = len(files)
    caller, provider = binding.caller, binding.provider
    for root in (left, right):
        root.mkdir()
        prepare(root, files)
    row["stage"] = "cold"
    async with session(binary, left, state, binding, row) as a:
        await a.verify()
        await a.status((0, n, n), "cold")
        row["stage"] = "warm"
        async with session(binary, right, state, binding, row) as b:
            await b.verify(include=True)
            await b.status((n, 0, 0), "warm")
            await overlays(a, b, rounds, limit)
            row["stage"] = "save"
            saved = "\n\n" + files[provider]
            b.notify("didOpen", provider, languageId=binding.language, version=3, text=files[provider])
            b.notify("didChange", provider, version=4, text=saved)
            (right / provider).write_bytes(saved.encode())
            b.notify("didSave", provider)
            await b.verify(shift=2)
            await b.status((n + 2, 0, 1), "saved", file=provider, version=4)
        await a.verify()
        await a.status((0, n, n), "isolated")
    unchanged(left, files)
    unchanged(right, {**files, provider: saved})

    # Both old processes have exited. Exactly one disk revision is new, even
    # though its contents previously appeared in a discarded editor buffer.
    row["stage"] = "restart"
    (right / caller).write_bytes(binding.mutant.encode())
    async with session(binary, right, state, binding, row) as c:
        await c.verify(shift=2, edited=True, include=True)
        await c.status((n - 1, 1, 1), "restart")
        row["stage"] = "watch"
        (right / caller).write_bytes(files[caller].encode())
        for stage in ("watched", "unchanged"):
            c.server.send(method="workspace/didChangeWatchedFiles", params={
                "changes": [{"uri": (right / caller).as_uri(), "type": 2}]})
            await c.verify(shift=2)
            await c.status((n, 1, 1), stage)
        row["stage"] = "rescan"
        (right / provider).write_bytes(files[provider].encode())
        await c.ask("oneLsp/rescan", {})
        await c.verify(include=True)
        await c.status((n + 1, 1, 1), "restored")
    unchanged(right, files)


async def run(args, report):
    binary = args.one_lsp.resolve(strict=True)
    with binary.open("rb") as stream:
        report["executableSha256"] = file_digest(stream, "sha256").hexdigest()
    for language in args.languages:
        binding = Binding(language)
        for mode in args.modes:
            row = {"language": language, "mode": mode, "caseSha256": binding.project.digest, "stage": "setup",
                   "verifiedRequests": 0, "verifiedEmpty": 0, "checkpoints": {}, "cleanExits": 0}
            report["runs"].append(row)
            with TemporaryDirectory() as temp:
                async with asyncio.timeout(args.case_timeout):
                    await lifecycle(binary, Path(temp).resolve(), binding, row, args.rounds, args.max_rss_growth_mib * MIB)
            row["stage"] = "passed"
            print(language, mode, row["stage"], flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--one-lsp", required=True, type=Path)
    parser.add_argument("--out", type=Path, required=True, help="JSON report file")
    parser.add_argument("--languages", nargs="+", choices=LANGUAGES, default=LANGUAGES)
    parser.add_argument("--modes", nargs="+", choices=MODES, default=MODES)
    parser.add_argument("--rounds", type=int, default=24)
    parser.add_argument("--case-timeout", type=int, default=90)
    parser.add_argument("--max-rss-growth-mib", type=int, default=32)
    args = parser.parse_args()
    if (args.rounds < 8 or min(args.case_timeout, args.max_rss_growth_mib) < 1
            or any(len(seq) != len(set(seq)) for seq in (args.modes, args.languages))):
        parser.error("use unique selectors, at least eight rounds and positive limits")
    report = {"passed": False, "system": platform.system(), "machine": platform.machine(),
              "python": platform.python_version(), "rounds": args.rounds, "caseTimeoutSeconds": args.case_timeout,
              "maxRssGrowthMiB": args.max_rss_growth_mib, "runs": []}
    try:
        asyncio.run(run(args, report))
        report["passed"] = True
    except (Exception, KeyboardInterrupt) as error:
        report["failure"] = str(error) if isinstance(error, Failure) else type(error).__name__
        print("lifecycle failed", report["failure"], file=sys.stderr)
    try:
        args.out.parent.mkdir(parents=True, exist_ok=True)
        args.out.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    except OSError:
        print("could not save lifecycle report", file=sys.stderr)
        return 1
    return int(not report["passed"])


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    raise SystemExit(main())
