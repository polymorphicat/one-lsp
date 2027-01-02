#!/usr/bin/env python3
r"""Compare one installed stdio server with the original pinned navigation sites.

Example from the repository root

    python3 -B bench/navigation/native_probe.py --project perl --root "$sources/perl" \
        --server-version PerlNavigator@0.8.20 -- perlnavigator --stdio

Use a trusted command in an offline environment. Servers may execute project
code or try to resolve dependencies. A private project copy and temporary HOME
are not an OS sandbox. Put optional initializationOptions and settings in one
JSON object. Record setup and the installed version separately. The JSON on
stdout contains neither the argument list nor the configuration contents.

Each listed method runs once per original site in manifest order with only
the caller open. The fixed delay after didOpen is not a readiness check.
For a separate Swift diagnostic, --sourcekit-poll-index issues one
workspace/_pollIndex request after the first didOpen and fixed delay.
A failed barrier is a setup failure. Its time is recorded separately from
the command latency and still counts toward launch-to-first-response.
Medians cover valid replies including empty and incorrect answers. RSS sums
the process tree at each sample and excludes shutdown. It can miss brief
peaks and count shared pages twice. A few sites cannot establish project-wide
accuracy or steady-state latency. Exit 0 requires an exact match and no
failures among supported methods. Exit 1 indicates a mismatch, request
failure or all methods unsupported. Exit 2 indicates a setup or run failure.
"""
import argparse
import asyncio
from collections import Counter
from hashlib import sha256
import json
import os
from pathlib import Path
import platform
import re
import shutil
import signal
from statistics import median
import sys
from tempfile import TemporaryDirectory
from time import monotonic
from urllib.parse import unquote, urlsplit

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation.repositories import REPOS, SITES, methods
from navigation.scoring import compare, passed
from performance.transport import Server
from prepare import verify

try:
    import psutil
    from performance.metrics import Memory
except ModuleNotFoundError as exc:
    if exc.name != "psutil":
        raise
    Memory = None

PROJECTS = ("clojure", "elixir", "haskell", "julia", "perl", "powershell", "r", "ruby", "sql", "swift")
METHODS = ("definition", "declaration", "implementation")


def bounds(span):
    start, end = [(span[k]["line"], span[k]["character"]) for k in ("start", "end")]
    if start > end or any(type(n) is not int or not 0 <= n < 2**31 for n in (*start, *end)):
        raise ValueError("invalid range")
    return start, end


def normalized(root, result):
    """Use Location starts or LocationLink selection starts, in UTF-16 units."""
    locations = set()
    malformed = external = duplicates = 0
    if result is None:
        result = []
    for item in result if isinstance(result, list) else [result]:
        try:
            if not isinstance(item, dict) or ("uri" in item) == ("targetUri" in item):
                raise ValueError("expected one location or link")
            if "targetUri" in item:
                uri = item["targetUri"]
                first, last = bounds(item["targetRange"])
                start, end = bounds(item["targetSelectionRange"])
                if start < first or end > last:
                    raise ValueError("invalid selection")
                if "originSelectionRange" in item:
                    bounds(item["originSelectionRange"])
            else:
                uri = item["uri"]
                start, _ = bounds(item["range"])
            parts = urlsplit(uri)
            if not parts.scheme or parts.query or parts.fragment:
                raise ValueError("invalid target URI")
            path = Path(os.path.normpath(unquote(parts.path, errors="strict")))
            if parts.scheme != "file" or parts.netloc not in ("", "localhost") or not path.is_relative_to(root):
                external += 1
                continue
            at = (path.relative_to(root).as_posix(), *start)
            duplicates += at in locations
            locations.add(at)
        except (AttributeError, KeyError, TypeError, ValueError):
            malformed += 1
    return dict(locations=sorted(locations), malformed=malformed, external=external, duplicates=duplicates)


def providers(caps):
    if not isinstance(caps, dict) or caps.get("positionEncoding", "utf-16") != "utf-16":
        raise ValueError("expected UTF-16 capabilities")
    return [m for m in METHODS if caps.get(m + "Provider") is True or isinstance(caps.get(m + "Provider"), dict)]


def documents(root, key):
    """Freeze callers and check the spelling at every original source and target."""
    sources = {}
    for site in SITES[key]:
        targets = [point for method in methods(site) for point in site[method]]
        for name, line, col in [site["site"], *targets]:
            if name not in sources:
                path = (root / name).resolve()
                if not path.is_relative_to(root):
                    raise ValueError("invalid site path")
                sources[name] = path.read_bytes().decode()
            lines = sources[name].split("\n")
            if not 0 <= line < len(lines) or col < 0:
                raise ValueError("invalid site position")
            suffix = lines[line].encode("utf-16-le")[2 * col:].decode("utf-16-le")
            if not suffix.startswith(site["symbol"]):
                raise ValueError("stale site")
    return sources


class NativeServer(Server):
    def respond(self, msg):
        if msg["method"] != "workspace/configuration" or "id" not in msg:
            return super().respond(msg)
        result = []
        for item in msg["params"]["items"]:
            value = self.settings
            if item.get("section"):
                for key in item["section"].split("."):
                    value = value.get(key) if isinstance(value, dict) else None
            result.append(value)
        self.send(id=msg["id"], result=result)


def ms(seconds):
    return round(seconds * 1000, 3)


def score(root, site, method, response):
    if response is None:
        reply = {"locations": [], "unsupported": True}
    elif response.error is not None:
        reply = {"locations": [], "error": response.error, "unsupported": response.error == -32601}
    else:
        reply = normalized(root, response.result)
    checked = compare(site[method], reply)
    status = checked["status"]
    checked["status"] = {"empty": "missing", "partial": "missing", "extra": "wrong"}.get(status, status)
    if reply.get("error") == "timeout":
        checked["status"] = "timeout"
    return {"site": site["site"], "method": method, "reply": reply, **checked,
            "ms": ms(response.end - response.start) if response is not None else None}


def summary(rows):
    out = {}
    for method in METHODS:
        group = [row for row in rows if row["method"] == method]
        if not group:
            continue
        replies = [row["ms"] for row in group if row["status"] in ("exact", "missing", "wrong")]
        out[method] = {"sites": len(group), "counts": dict(Counter(r["status"] for r in group)),
                       "firstQueryMs": group[0]["ms"], "firstStatus": group[0]["status"], "replies": len(replies),
                       "medianReplyMs": median(replies) if replies else None}
    return out


async def exercise(server, args, root, sources, config, start, report):
    server.settings = config.get("settings")
    report["stage"] = "initialize"
    init = await server.request("initialize", {
        "processId": os.getpid(), "rootUri": root.as_uri(), "workspaceFolders": server.folders,
        "initializationOptions": config.get("initializationOptions", {}),
        "capabilities": {"general": {"positionEncodings": ["utf-16"]},
                         "workspace": {"workspaceFolders": True, "configuration": True},
                         "textDocument": {m: {"linkSupport": True} for m in METHODS}},
    }, args.startup_timeout)
    report["launchToInitializeMs"] = ms(init.end - start)
    if init.error is not None or not isinstance(init.result, dict):
        report["failure"] = {"stage": "initialize", "error": init.error or "malformed"}
        return
    advertised = report["advertised"] = providers(init.result.get("capabilities"))
    info = init.result.get("serverInfo")
    version = info.get("version") if isinstance(info, dict) else None
    if isinstance(version, str) and re.fullmatch(r"[\w.+-]+", version):
        report["reportedVersion"] = version
    server.send(method="initialized", params={})
    server.initialized = True
    if server.settings is not None:
        server.send(method="workspace/didChangeConfiguration", params={"settings": server.settings})
    report["stage"] = "query"
    for site in SITES[args.project]:
        name, line, col = site["site"]
        doc = {"uri": (root / name).as_uri()}
        params = {"textDocument": doc, "position": {"line": line, "character": col}}
        server.send(method="textDocument/didOpen", params={"textDocument": {
            **doc, "languageId": REPOS[args.project]["language"], "version": 1, "text": sources[name]}})
        await asyncio.sleep(args.settle)
        if args.sourcekit_poll_index and "indexBarrier" not in report:
            barrier = await server.request("workspace/_pollIndex", {}, args.startup_timeout)
            report["indexBarrier"] = {"method": "workspace/_pollIndex", "ms": ms(barrier.end - barrier.start)}
            if barrier.error is not None:
                report["failure"] = {"stage": "indexBarrier", "error": barrier.error}
                return
        for method in methods(site):
            response = None
            if method in advertised:
                response = await server.request("textDocument/" + method, params, args.timeout)
                report.setdefault("launchToFirstQueryEndMs", ms(response.end - start))
            report["rows"].append(score(root, site, method, response))
        server.send(method="textDocument/didClose", params={"textDocument": doc})


async def run(args, config, report):
    key = args.project
    report["stage"] = "verify"
    verify(key, args.root)
    with TemporaryDirectory() as folder:
        state = Path(folder).resolve()
        root = shutil.copytree(args.root, state / key, symlinks=True)
        verify(key, root)
        sources = documents(root, key)
        report["stage"] = "launch"
        start = monotonic()
        server = await NativeServer.launch(args.command, {key: root}, state / "state")
        memory = None
        try:
            if Memory is not None:
                try:
                    memory = Memory(start)
                    memory.add(server.process.pid)
                    memory.thread.start()
                except psutil.Error:
                    memory = None
            await exercise(server, args, root, sources, config, start, report)
            report["stage"] = "shutdown"
        finally:
            try:
                if memory is not None:
                    metrics = memory.finish(start, monotonic())
                    report["rss"] = {k: metrics[k] for k in
                                     ("peakRssMiB", "peakProcesses", "samples", "sampleTargetMs")}
            finally:
                await asyncio.wait_for(server.close(), 10)
        report["stage"] = "recheck"
        verify(key, args.root)
        if documents(root, key) != sources:
            raise ValueError("server changed a checked file")


def main():
    cli = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    cli.add_argument("--project", required=True, choices=PROJECTS)
    cli.add_argument("--root", required=True, type=Path, help="prepared project directory")
    cli.add_argument("--server-version", required=True, help="installed server and version, e.g. sqls@0.2.48")
    cli.add_argument("--config", type=Path, help="JSON containing initializationOptions and/or settings")
    cli.add_argument("--startup-timeout", type=float, default=120)
    cli.add_argument("--timeout", type=float, default=30, help="seconds per navigation request")
    cli.add_argument("--sourcekit-poll-index", action="store_true", help="wait for the Swift index once after opening")
    cli.add_argument("--settle", type=float, default=0, help="fixed seconds after each didOpen")
    cli.add_argument("command", nargs=argparse.REMAINDER)
    args = cli.parse_args()
    if args.sourcekit_poll_index and args.project != "swift":
        cli.error("--sourcekit-poll-index requires --project swift")
    if len(args.command) < 2 or args.command.pop(0) != "--":
        cli.error("supply the installed command and arguments after --")
    if not re.fullmatch(r"[\w.+@-]+", args.server_version):
        cli.error("use a public version label without paths")
    if not (all(0 < t < float("inf") for t in (args.startup_timeout, args.timeout))
            and 0 <= args.settle < float("inf")):
        cli.error("use finite positive timeouts and a non-negative delay")
    try:
        config = json.loads(args.config.read_bytes()) if args.config else {}
    except (OSError, ValueError):
        cli.error("could not read the JSON configuration")
    if (not isinstance(config, dict) or set(config) - {"initializationOptions", "settings"}
            or not all(isinstance(value, dict) for value in config.values())):
        cli.error("expected JSON objects for initializationOptions and settings")
    key = args.project
    report = {"key": key, **REPOS[key], "serverVersionLabel": args.server_version,
              "platform": [platform.system(), platform.machine()], "python": platform.python_version(),
              "sitesSha256": sha256(json.dumps(SITES[key], sort_keys=True).encode()).hexdigest(),
              "configSha256": sha256(json.dumps(config, sort_keys=True).encode()).hexdigest(),
              "startupTimeoutSeconds": args.startup_timeout, "timeoutSeconds": args.timeout,
              "settleSeconds": args.settle, "rss": None, "rows": []}
    try:
        asyncio.run(run(args, config, report))
    except (OSError, ValueError, KeyboardInterrupt) as exc:
        report["failure"] = {"stage": report.get("stage"), "error": type(exc).__name__}
    report.pop("stage", None)
    report["byMethod"] = summary(report["rows"])
    print(json.dumps(report, indent=2))
    return 2 if "failure" in report else int(not passed(report["rows"], False))


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    raise SystemExit(main())
