"""One deterministic, editor-free trace shared by both sides of the comparison."""
import asyncio
import hashlib
import json
import re
import sys
from pathlib import Path
from time import monotonic

BENCH = Path(__file__).resolve().parents[1]
sys.path[:0] = [str(BENCH), str(BENCH / "accuracy")]
from accuracy.run import validate
from large import inputs, opened
from probes import normalized, point, relative
from projects import PROJECTS
from metrics import milliseconds

METHOD = {
    "definition": "textDocument/definition", "references": "textDocument/references",
    "documentSymbol": "textDocument/documentSymbol", "workspaceSymbol": "workspace/symbol",
    "edit": "textDocument/documentSymbol",
}
DECLARATIONS = {
    "go": "func {name}() int {{ return {value} }}",
    "ts": "export function {name}(): number {{ return {value}; }}",
    "rs": "pub fn {name}() -> u32 {{ {value} }}",
    "py": "def {name}(): return {value}",
    "zig": "pub fn {name}() u32 {{ return {value}; }}",
    "lua": "local function {name}() return {value} end",
    "dart": "int {name}() => {value};",
}


def anchor(root, key):
    case = PROJECTS[key]
    _, _, _, use, dest = inputs(root, case)
    return {"path": case["caller"], **use["position"], "symbol": case["symbol"],
            "definition": {"path": case["target"], **dest["position"]}}


def ordered_files(queries):
    seen = set()
    for query in queries:
        for item in (query, query["definition"]):
            if item["path"] not in seen:
                seen.add(item["path"])
                yield item["path"]


def prepare(sources, keys, plans, count):
    """Select by native plan order only. Never use any candidate reply as a filter."""
    if count < 2 * len(keys):
        raise ValueError("open the caller and declaration for each project")
    files, queries, ids = {}, {}, {}
    for key in keys:
        root = sources / key
        data = (plans / (key + ".json")).read_bytes()
        plan = json.loads(data)
        ids[key] = {"repo": plan["repo"], "revision": plan["revision"],
                    "planSha256": hashlib.sha256(data).hexdigest(),
                    "sourceSha256": validate(root, key, plan)}
        queries[key] = [anchor(root, key), *plan["queries"]]
        files[key] = iter(ordered_files(queries[key]))
    selected = []
    while len(selected) < count:
        before = len(selected)
        for key in keys:
            path = next(files[key], None)
            if path:
                selected.append((key, path))
            if len(selected) == count:
                break
        if before == len(selected):
            raise ValueError(f"only {before} distinct files in these plans")
    opened_files = set(selected)
    tasks = {k: [q for q in qs if (k, q["path"]) in opened_files and
                 (k, q["definition"]["path"]) in opened_files] for k, qs in queries.items()}
    return {"inputs": ids, "files": selected, "queries": tasks}


def declaration(key, number):
    name = f"oneLspBenchEdit{number:04}"
    if key in ("py", "rs"):
        name = f"one_lsp_bench_edit_{number:04}"
    return name, DECLARATIONS[key].format(name=name, value=number)


def changes(key, text, number, incremental):
    # An unconditional Lua module return must remain the last statement.
    # All additions in the locked files are after the workload's source spans.
    offset = text.rindex("\nreturn ") + 1 if key == "lua" else len(text)
    if offset and text[offset - 1] != "\n":
        raise ValueError("expected an insertion point at the beginning of a line")
    row = text.count("\n", 0, offset)
    name, code = declaration(key, number)
    inserted = code + "\n"
    if incremental:
        span = {"start": {"line": row, "character": 0},
                "end": {"line": row + int(number > 1), "character": 0}}
        return name, {"range": span, "text": inserted}
    return name, {"text": text[:offset] + inserted + text[offset:]}


def same_name(display, symbol):
    # Some servers add a container or function signature to a symbol name.
    return isinstance(display, str) and bool(re.search(
        r"(?:^|[.:])" + re.escape(symbol) + r"(?=$|\s*\()", display.strip()))


def position(item):
    return item["path"], item["line"], item["character"]


def classify(root, method, query, reply):
    """Validate selected locations and semantic visibility, not response truthiness."""
    if reply.error is not None:
        status = "timeout" if reply.error == "timeout" else "error"
        return {"status": status, "error": reply.error}
    value = reply.result
    if value is None or value == []:
        return {"status": "empty", "results": 0}
    if method in ("definition", "references"):
        matches = normalized(root, value)
        expected = query["definition"] if method == "definition" else query
        ok = position(expected) in matches["locations"]
        return {"status": "valid" if ok else "miss", "results": len(matches["locations"]),
                "external": matches["external"], "malformed": matches["malformed"]}
    if not isinstance(value, list):
        return {"status": "error", "error": "malformed"}
    valid = False
    for item in value:
        if not isinstance(item, dict) or not isinstance(item.get("name"), str):
            continue
        location = item.get("location") or {}
        if not isinstance(location, dict):
            continue
        uri = location.get("uri")
        if method == "workspaceSymbol":
            if same_name(item["name"], query["symbol"]) and uri and relative(root, uri) == query["definition"]["path"]:
                valid = True
                break
        elif (("range" in item and "selectionRange" in item) or
              (uri and "range" in location and relative(root, uri) == query["path"])):
            if method == "documentSymbol" or same_name(item["name"], query["symbol"]):
                valid = True
                break
    return {"status": "valid" if valid else "miss", "results": len(value)}


class Trace:
    def __init__(self, args, plan, servers, start):
        self.args = args
        self.plan = plan
        self.servers = servers
        self.start = start
        self.events = []
        self.ttfr = {key: None for key in plan["inputs"]}
        self.text = {(k, path): (args.sources / k / path).read_text(encoding="utf-8")
                     for k, path in plan["files"]}
        self.opened = set()

    def open(self, key, path):
        if (key, path) not in self.opened:
            uri = (self.args.sources / key / path).as_uri()
            opened(self.servers[key], {"textDocument": {"uri": uri}}, PROJECTS[key]["language"],
                   self.text[key, path])
            self.opened.add((key, path))

    async def first(self, key, init):
        query = self.plan["queries"][key][0]
        self.open(key, query["path"])
        root = self.args.sources / key
        params = point(root, query)
        end = init.start + self.args.startup_timeout
        while (left := end - monotonic()) > 0:
            reply = await self.servers[key].request(METHOD["definition"], params, left)
            outcome = classify(root, "definition", query, reply)
            self.record(reply, outcome, key, "first", 0)
            if outcome["status"] == "valid" and reply.end <= end:
                self.ttfr[key] = milliseconds(reply.end - init.start)
                return
            if outcome.get("error") in ("disconnected", "timeout"):
                return
            await asyncio.sleep(min(0.25, max(0.0, end - monotonic())))

    def record(self, reply, outcome, key, method, index, **fields):
        self.events.append({"project": key, "method": method, "index": index,
                            "atMs": milliseconds(reply.start - self.start),
                            "ms": milliseconds(reply.end - reply.start), **outcome, **fields})

    async def edit(self, key, number):
        server = self.servers[key]
        path = self.plan["queries"][key][0]["path"]
        if server.sync == "none":
            self.events.append({"project": key, "method": "edit", "index": number,
                                "status": "error", "error": "unsupportedSync", "sync": "none"})
            return
        name, change = changes(key, self.text[key, path], number, server.sync == "incremental")
        root = self.args.sources / key
        doc = {"uri": (root / path).as_uri()}
        start = monotonic()
        server.send(method="textDocument/didChange", params={
            "textDocument": {**doc, "version": number + 1}, "contentChanges": [change],
        })
        deadline = start + self.args.edit_timeout
        probes = []
        while True:
            left = max(0.001, deadline - monotonic())
            reply = await server.request(METHOD["edit"], {"textDocument": doc}, left)
            result = classify(root, "edit", {"path": path, "symbol": name}, reply)
            probes.append({"atMs": milliseconds(reply.end - start), **result})
            if result["status"] not in ("empty", "miss"):
                break
            if monotonic() >= deadline:
                break
            await asyncio.sleep(min(0.05, max(0, deadline - monotonic())))
        reply.start = start
        if result["status"] in ("miss", "empty") or reply.end > deadline and result["status"] == "valid":
            result = {"status": "timeout", "error": "timeout"}
        self.record(reply, result, key, "edit", number, marker=name, probes=probes,
                    sync=server.sync)

    def request(self, method, number):
        keys = list(self.servers)
        if method == "documentSymbol":
            index = number % len(self.plan["files"])
            key, path = self.plan["files"][index]
            query = {"path": path}
            params = {"textDocument": {"uri": (self.args.sources / key / path).as_uri()}}
        else:
            key = keys[number % len(keys)]
            queries = self.plan["queries"][key]
            index = (number // len(keys)) % len(queries)
            query = queries[index]
            if method == "workspaceSymbol":
                params = {"query": query["symbol"]}
            else:
                # Some native servers omit the cursor from references. Start at
                # the declaration and look for a separately verified use site.
                source = query["definition"] if method == "references" else query
                params = point(self.args.sources / key, source)
                if method == "references":
                    params["context"] = {"includeDeclaration": False}
        call = self.servers[key].request(METHOD[method], params, self.args.timeout)
        return (key, method, index, query), call

    async def burst(self, methods):
        # Delay answer inspection until the whole batch has arrived, so
        # matching a large references list cannot slow a peer's measurement.
        cells = [(method, n) for n in range(self.args.requests) for method in methods]
        for i in range(0, len(cells), self.args.concurrency):
            labels, requests = zip(*(self.request(*cell) for cell in cells[i:i + self.args.concurrency]))
            replies = await asyncio.gather(*requests)
            for (key, method, index, query), reply in zip(labels, replies):
                result = classify(self.args.sources / key, method, query, reply)
                self.record(reply, result, key, method, index, batch=i // self.args.concurrency)

    async def run(self):
        for key, path in self.plan["files"]:
            self.open(key, path)
        keys = list(self.servers)
        for i in range(self.args.edits):
            await self.edit(keys[i % len(keys)], 1 + i // len(keys))
        await self.burst(("definition", "references"))
        await self.burst(("documentSymbol", "workspaceSymbol"))
