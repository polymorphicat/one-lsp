"""Compare actual LSP responses without any editor. Requires Python 3.10+ and psutil."""

import argparse
import json
import os
import queue
import signal
import statistics
import subprocess
import tempfile
import threading
import time
from pathlib import Path
from urllib.parse import unquote, urlparse

import psutil
from fixtures import CASES

now = time.monotonic


def elapsed(start):
    return round((now() - start) * 1000, 2)


class Sample:
    def __init__(self, child):
        self.process = psutil.Process(child.pid)
        self.peak = self.count = 0
        self.cpu = {}
        self.stop = threading.Event()

    def run(self):
        while not self.stop.is_set():
            self.measure()
            self.stop.wait(0.02)

    def measure(self):
        try:
            group = [self.process] + self.process.children(recursive=True)
        except psutil.Error:
            return
        rss = 0
        for proc in group:
            try:
                rss += proc.memory_info().rss
                cpu = proc.cpu_times()
                self.cpu[proc.pid] = cpu.user + cpu.system
            except psutil.Error:
                pass
        self.count = max(self.count, len(group))
        self.peak = max(self.peak, rss)


def frames(stream, messages):
    try:
        while True:
            size = 0
            while True:
                line = stream.readline()
                if not line:
                    return
                if line.lower().startswith(b"content-length:"):
                    size = int(line.split(b":", 1)[1])
                if not line.strip() and size:
                    break
            data = stream.read(size)
            if len(data) < size:  # Server exited while writing a notification.
                return
            messages.put(json.loads(data))
    finally:
        messages.put(None)


class Client:
    def __init__(self, command, root, log, *, monitor=True):
        self.root = root
        self.folder = {"uri": root.as_uri(), "name": "demo"}
        self.latest = {}
        self.messages = queue.Queue()
        self.serial = 0
        self.last_error = None
        self.start = now()
        self.proc = subprocess.Popen(
            command,
            cwd=root,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=log,
            start_new_session=True,
        )
        self.sample = Sample(self.proc) if monitor else None
        if self.sample is not None:
            self.thread = threading.Thread(target=self.sample.run, daemon=True)
            self.thread.start()
        threading.Thread(target=frames, args=(self.proc.stdout, self.messages), daemon=True).start()

    def send(self, **params):
        data = json.dumps({"jsonrpc": "2.0", **params}).encode()
        self.proc.stdin.write(f"Content-Length: {len(data)}\r\n\r\n".encode() + data)
        self.proc.stdin.flush()

    def next(self, until):
        try:
            msg = self.messages.get(timeout=max(0, until - now()))
        except queue.Empty:
            raise TimeoutError("response timeout") from None
        if msg is None:
            raise EOFError("server exited")
        if "method" in msg:
            method, params = msg["method"], msg.get("params") or {}
            if "id" in msg:
                result = None
                if method == "workspace/configuration":
                    result = [None for _ in params["items"]]
                elif method == "workspace/workspaceFolders":
                    result = [self.folder]
                elif method == "workspace/applyEdit":
                    result = {"applied": False}
                self.send(id=msg["id"], result=result)
            if method == "textDocument/publishDiagnostics":
                self.latest[params["uri"]] = params
        return msg

    def ask(self, name, params, limit=12):
        self.serial += 1
        self.send(id=self.serial, method=name, params=params)
        until = now() + limit
        while True:
            m = self.next(until)
            if "method" not in m and m.get("id") == self.serial:
                self.last_error = m.get("error")
                return m.get("result")

    def close(self):
        if self.sample is not None:
            self.sample.stop.set()
            self.thread.join(1)
            self.sample.measure()
        try:
            self.ask("shutdown", None, 2)
            self.send(method="exit", params=None)
            self.proc.wait(timeout=2)
        except (OSError, EOFError, TimeoutError, subprocess.TimeoutExpired):
            pass
        finally:
            try:
                os.killpg(self.proc.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            self.proc.wait(timeout=5)
            self.proc.stdin.close()
            self.proc.stdout.close()


def point(uri, code, token):
    i = code.rindex(token)
    return {
        "textDocument": {"uri": uri},
        "position": {"line": code.count("\n", 0, i), "character": i - code.rfind("\n", 0, i) - 1},
    }


def matches(result, wanted):
    def url(uri):
        return unquote(urlparse(uri).path)

    for loc in result if isinstance(result, list) else [result]:
        if not loc or url(loc.get("uri") or loc.get("targetUri", "")) != url(wanted["textDocument"]["uri"]):
            continue
        span = loc.get("targetSelectionRange") or loc["range"]
        start, end, pos = span["start"], span["end"], wanted["position"]
        if start == pos or (
            start["line"] == end["line"] == pos["line"]
            and start["character"] <= pos["character"] < end["character"]
        ):
            return True
    return False


def open_case(c, lang, case, row, deadline, *, editing=False):
    opts = {"languages": [lang], "indexMode": "onDemand"} if row["side"] == "one" else {}
    if row["side"] == "native" and lang == "rust":
        opts = {"diagnostics": {"experimental": {"enable": True}}}
        if os.environ.get("RUST_SRC_PATH"):
            opts["cargo"] = {"sysrootSrc": os.environ["RUST_SRC_PATH"]}
    cap = {
        "workspace": {"workspaceFolders": True, "diagnostics": {"refreshSupport": True}},
        "window": {"workDoneProgress": True},
        "textDocument": {
            "diagnostic": {},
            "publishDiagnostics": {"versionSupport": True},
            "hover": {"contentFormat": ["markdown", "plaintext"]},
            "signatureHelp": {},
            "selectionRange": {},
            "documentHighlight": {},
            "documentSymbol": {},
            "references": {},
            "definition": {},
        },
        "general": {"positionEncodings": ["utf-16"]},
    }
    if editing:
        cap["workspace"].update(workspaceEdit={"documentChanges": True}, symbol={})
        cap["textDocument"].update(rename={"prepareSupport": True}, completion={}, formatting={})
    info = c.ask(
        "initialize",
        {
            "processId": os.getpid(),
            "rootUri": c.root.as_uri(),
            "rootPath": str(c.root),
            "workspaceFolders": [c.folder],
            "initializationOptions": opts,
            "capabilities": cap,
        },
        60,
    )
    row["initMs"] = elapsed(c.start)
    caps = info["capabilities"]
    row["capabilities"] = [
        k for k, v in caps.items() if k.endswith("Provider") and v is not False and v is not None
    ]
    c.send(method="initialized", params={})
    uri = (c.root / case.caller).as_uri()
    to = (c.root / case.target).as_uri()
    use = point(uri, case.code, case.symbol)
    decl = point(to, case.declaration, case.symbol)
    for name, body in [(to, case.declaration), (uri, case.code)]:
        c.send(
            method="textDocument/didOpen",
            params={"textDocument": {"uri": name, "languageId": lang, "version": 1, "text": body + "\n"}},
        )
    until = now() + deadline
    attempts = 0
    while True:
        attempts += 1
        result = c.ask("textDocument/definition", use, deadline)
        if matches(result, decl):
            row["firstDefinitionMs"] = elapsed(c.start)
            break
        if now() > until or row["side"] == "one":
            row["definitionMiss"] = True
            break
        time.sleep(0.1)
    row["attempts"] = attempts
    return use, decl, caps


def measure(c, lang, case, row, deadline):
    use, decl, _ = open_case(c, lang, case, row, deadline)
    uri = use["textDocument"]["uri"]
    if "firstDefinitionMs" in row:
        warm = []
        for _ in range(5):
            start = now()
            if matches(c.ask("textDocument/definition", use), decl):
                warm.append(elapsed(start))
        if len(warm) == 5:
            row["warmDefinitionMs"] = statistics.median(warm)
    start = now()
    if matches(c.ask("textDocument/references", {**decl, "context": {"includeDeclaration": False}}), use):
        row["referencesMs"] = elapsed(start)
    c.sample.measure()
    row["navigationMiB"] = round(c.sample.peak / 2**20, 2)
    pull = "diagnosticProvider" in row["capabilities"]
    row["diagnosticMode"] = "pull" if pull else "push"
    for version, body in [(2, case.broken()), (3, case.code + "\n")]:
        start = now()
        c.latest.pop(uri, None)
        c.send(
            method="textDocument/didChange",
            params={"textDocument": {"uri": uri, "version": version}, "contentChanges": [{"text": body}]},
        )
        until = now() + 8
        while now() < until:
            if pull:
                reply = c.ask("textDocument/diagnostic", {"textDocument": {"uri": uri}}, 25)
                if not reply or "items" not in reply:
                    time.sleep(0.1)
                    continue
                items = reply["items"]
                if reply and "oneLsp" in reply:
                    row["analysis"] = reply["oneLsp"]
            else:
                try:
                    c.next(until)
                except TimeoutError:
                    break
                if uri not in c.latest:
                    continue
                event = c.latest.pop(uri)
                if event.get("version") not in (None, version):
                    continue
                row["versionedPush"] = event.get("version") is not None
                items = event["diagnostics"]
            errors = [d for d in items if d.get("severity", 1) == 1 or lang == "shellscript"]
            if version == 2:
                found = [
                    d
                    for d in errors
                    if d["range"]["start"]["line"] == use["position"]["line"]
                    and d.get("code")
                    not in ("MISSING_BUILT_IN_DECLARATION", "UNRESOLVED_REFERENCE", "E0425")
                    and (
                        (
                            lang == "shellscript"
                            and (str(d.get("code", "")).startswith("SC1") or d.get("code") == "syntax")
                        )
                        or lang != "shellscript"
                        and any(
                            term in d["message"].lower()
                            for term in (
                                "type",
                                "expected",
                                "required:",
                                "incompatible",
                                "convert",
                                "assign",
                                "argument",
                                "no matching",
                                "mismatch",
                            )
                        )
                    )
                ]
                if found:
                    row["errorMs"] = elapsed(start)
                    row["errorCode"] = found[0].get("code")
                    row["diagnostic"] = found[0]["message"].splitlines()[0][:156]
                    break
            elif not errors and "errorMs" in row:
                row["clearMs"] = elapsed(start)
                break
            if pull:
                if row["side"] == "one" or row.get("analysis", {}).get("state") == "syntaxOnly":
                    break
                time.sleep(0.1)
        if "errorMs" not in row:
            c.send(
                method="textDocument/didChange",
                params={
                    "textDocument": {"uri": uri, "version": 3},
                    "contentChanges": [{"text": case.code + "\n"}],
                },
            )
            break
    c.sample.measure()
    row["analysisMiB"] = round(c.sample.peak / 2**20, 2)
    # Probe actual responses separately. Providers can be global even when
    # only a subset of a server's supported languages implements the feature.
    probes = row["probes"] = {}
    pos = dict(use["position"], character=use["position"]["character"] + 1)
    for op in ("hover", "signatureHelp", "documentHighlight", "selectionRange", "documentSymbol"):
        if op + "Provider" not in row["capabilities"]:
            probes[op] = False
            continue
        try:
            params = dict(use, position=pos)
            if op == "signatureHelp":
                if lang == "shellscript":
                    continue
                params = point(uri, case.code, "7")
            if op == "selectionRange":
                params = {"textDocument": use["textDocument"], "positions": [pos]}
            if op == "documentSymbol":
                params = {"textDocument": decl["textDocument"]}
            answer = c.ask("textDocument/" + op, params)
            if op in ("selectionRange", "documentHighlight"):
                probes[op] = any(
                    (item["range"]["start"]["line"], item["range"]["start"]["character"])
                    <= (pos["line"], pos["character"])
                    < (item["range"]["end"]["line"], item["range"]["end"]["character"])
                    for item in answer or []
                )
            elif op == "hover":
                probes[op] = bool(
                    answer and answer.get("contents") and case.symbol in json.dumps(answer["contents"])
                )
            elif op == "signatureHelp":
                probes[op] = bool(
                    answer
                    and answer.get("signatures")
                    and any(s.get("parameters") for s in answer["signatures"])
                )
            elif op == "documentSymbol":
                probes[op] = bool(answer and case.symbol in json.dumps(answer))
        except (KeyError, TypeError, TimeoutError):
            probes[op] = False


def run(lang, side, cmd, trial, logs, deadline, probe=measure, *, case=None):
    row = {"language": lang, "side": side, "trial": trial}
    with tempfile.TemporaryDirectory(prefix="one-bench-") as tmp:
        root = Path(tmp) / "srcproject"
        case = case or CASES[lang]
        case.setup(root, lang)
        argv = [
            arg.replace("{root}", str(root))
            .replace("{dotty}", os.environ.get("ONE_LSP_BENCH_DOTTY", ""))
            .replace("{state}", str(Path(tmp) / "state"))
            for arg in cmd
        ]
        with (logs / f"{lang}-{side}-{trial}.log").open("wb") as log:
            c = Client(argv, root, log)
            try:
                probe(c, lang, case, row, deadline)
            except Exception as ex:
                row["failure"] = repr(ex)
            finally:
                c.close()
            row.update(
                peakMiB=round(c.sample.peak / 2**20, 2),
                cpuMs=round(sum(c.sample.cpu.values()) * 1000),
                maxProcesses=c.sample.count,
            )
    return row


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("--native", type=Path, default=Path(__file__).with_name("native.json"))
    ap.add_argument("--one", type=Path, required=True)
    ap.add_argument("--out", type=Path, required=True)
    ap.add_argument("--languages", nargs="+", default=list(CASES), choices=CASES)
    ap.add_argument("--sides", nargs="+", choices=["one", "native"], default=["one", "native"])
    ap.add_argument("--rounds", type=int, default=3)
    ap.add_argument("--timeout", type=int, default=25)
    args = ap.parse_args()
    cmds = json.loads(args.native.read_text())
    args.out.mkdir(parents=True, exist_ok=True)
    with (args.out / "results.jsonl").open("x") as out:
        for n in range(1, args.rounds + 1):
            for lang in args.languages:
                for side in args.sides if n % 2 else reversed(args.sides):
                    try:
                        row = run(
                            lang,
                            side,
                            cmds[lang] if side == "native" else [str(args.one.resolve())],
                            n,
                            args.out,
                            args.timeout,
                        )
                    except Exception as err:
                        row = dict(language=lang, side=side, trial=n, failure=repr(err))
                    print(json.dumps(row, ensure_ascii=False), file=out, flush=True)
                    print(
                        n,
                        side,
                        lang,
                        row.get("firstDefinitionMs"),
                        row.get("referencesMs"),
                        row.get("errorMs"),
                        row.get("clearMs"),
                        row.get("peakMiB"),
                        row.get("failure", ""),
                        flush=True,
                    )
