"""Multiplexed LSP stdio. One reader per process, one future per outstanding ID."""
import asyncio
import json
import os
import signal
from dataclasses import dataclass
from time import monotonic

from projects import native_options


def environment(state):
    """Isolate application state but retain the installed toolchains and dependencies."""
    env = os.environ.copy()
    home = os.path.expanduser("~")
    for key, default in (("CARGO_HOME", ".cargo"), ("RUSTUP_HOME", ".rustup"),
                         ("GOPATH", "go"), ("GOCACHE", ".cache/go-build"),
                         ("PUB_CACHE", ".pub-cache")):
        env.setdefault(key, os.path.join(home, default))
    for key in ("HOME", "TMPDIR", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME",
                "XDG_DATA_HOME", "ONE_LSP_INDEX_CACHE", "ONE_LSP_CACHE", "ZIG_GLOBAL_CACHE_DIR",
                "ZIG_LOCAL_CACHE_DIR"):
        path = state / key.lower()
        path.mkdir(exist_ok=True, parents=True)
        env[key] = str(path)
    env.pop("GOWORK", None)
    env.update(CARGO_NET_OFFLINE="true", GOPROXY="off", DART_SUPPRESS_ANALYTICS="1")
    return env


@dataclass
class Reply:
    start: float
    end: float
    result: object = None
    error: object = None


class Server:
    def __init__(self, process, roots):
        self.process = process
        self.folders = [{"name": k, "uri": path.as_uri()} for k, path in roots.items()]
        self.pending = {}
        self.serial = 0
        self.reader = asyncio.create_task(self.read())
        self.initialized = False

    @classmethod
    async def launch(cls, command, roots, state):
        env = environment(state)
        if command[0] == "lua-language-server":
            command = [*command, "--logpath=" + str(state / "log"),
                       "--metapath=" + str(state / "meta")]
        proc = await asyncio.create_subprocess_exec(
            *command, cwd=next(iter(roots.values())), env=env, start_new_session=True,
            stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.PIPE,
            stderr=asyncio.subprocess.DEVNULL)
        return cls(proc, roots)

    def send(self, **params):
        data = json.dumps({"jsonrpc": "2.0", **params}, separators=(",", ":"),
                          ensure_ascii=False).encode()
        self.process.stdin.write(f"Content-Length: {len(data)}\r\n\r\n".encode() + data)

    def respond(self, msg):
        # Informational notifications never block requests. No client-side
        # workspace edits, UI, downloads or dynamic project commands.
        if "id" not in msg:
            return
        answer = None
        if msg["method"] == "workspace/workspaceFolders":
            answer = self.folders
        elif msg["method"] == "workspace/configuration":
            answer = [None] * len(msg["params"]["items"])
        elif msg["method"] == "workspace/applyEdit":
            answer = {"applied": False}
        self.send(id=msg["id"], result=answer)

    async def read(self):
        stream = self.process.stdout
        try:
            while True:
                headers = await stream.readuntil(b"\r\n\r\n")
                length = next(int(h.split(b":", 1)[1]) for h in headers.splitlines()
                              if h.lower().startswith(b"content-length:"))
                if not 0 < length <= 128 * 1024 * 1024:
                    return
                data = await stream.readexactly(length)
                arrived = monotonic()
                msg = json.loads(data)
                if "method" in msg:
                    self.respond(msg)
                    continue
                future = self.pending.get(msg.get("id"))
                if future is not None and not future.done():
                    future.set_result((arrived, msg))
        except (asyncio.IncompleteReadError, asyncio.LimitOverrunError, ValueError,
                ConnectionError, KeyError, TypeError, StopIteration):
            pass
        finally:
            for task in self.pending.values():
                if not task.done():
                    task.set_result((monotonic(), {"error": {"code": "disconnected"}}))

    async def request(self, method, params, timeout):
        self.serial += 1
        serial = self.serial
        future = asyncio.get_running_loop().create_future()
        self.pending[serial] = future
        start = monotonic()
        try:
            if self.reader.done():
                return Reply(start, start, error="disconnected")
            self.send(id=serial, method=method, params=params)
            arrived, msg = await asyncio.wait_for(future, timeout)
            if arrived - start > timeout:
                return Reply(start, arrived, error="timeout")
            if "error" in msg:
                code = (msg.get("error") or {}).get("code")
                return Reply(start, arrived, error=code if isinstance(code, int) else "rpc")
            if "result" not in msg:
                return Reply(start, arrived, error="malformed")
            return Reply(start, arrived, msg["result"])
        except asyncio.TimeoutError:
            if not self.process.stdin.is_closing():
                self.send(method="$/cancelRequest", params={"id": serial})
            return Reply(start, monotonic(), error="timeout")
        except ConnectionError:
            return Reply(start, monotonic(), error="disconnected")
        finally:
            self.pending.pop(serial, None)

    async def initialize(self, projects, one, timeout):
        opts = ({"languages": [p["language"] for p in projects.values()],
                 "indexMode": "onDemand"} if one else native_options(next(iter(projects))))
        reply = await self.request("initialize", {
            "processId": os.getpid(), "rootUri": self.folders[0]["uri"],
            "workspaceFolders": self.folders, "initializationOptions": opts,
            "capabilities": {
                "workspace": {"workspaceFolders": True, "symbol": {}},
                "textDocument": {"documentSymbol": {"hierarchicalDocumentSymbolSupport": True},
                                 "definition": {}, "references": {},
                                 "publishDiagnostics": {"versionSupport": True}},
                "general": {"positionEncodings": ["utf-16"]},
                "window": {"workDoneProgress": True},
            },
        }, timeout)
        if reply.error is None:
            caps = (reply.result or {}).get("capabilities", {})
            if not caps or caps.get("positionEncoding", "utf-16") != "utf-16":
                reply.error = "unsupportedCapabilities"
            else:
                sync = caps.get("textDocumentSync")
                kind = sync.get("change") if isinstance(sync, dict) else sync
                self.sync = {1: "full", 2: "incremental"}.get(kind, "none")
                self.send(method="initialized", params={})
                self.initialized = True
        return reply

    async def close(self):
        try:
            if self.initialized and not self.reader.done():
                await self.request("shutdown", None, 3)
                self.send(method="exit", params=None)
                await asyncio.wait_for(self.process.wait(), 3)
        except (OSError, asyncio.TimeoutError):
            pass
        finally:
            # All descendants belong to a private session. Include any worker
            # left holding a pipe after the parent has already exited.
            try:
                os.killpg(self.process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            self.process.stdin.close()
            await self.process.wait()
            self.reader.cancel()
            await asyncio.gather(self.reader, return_exceptions=True)
