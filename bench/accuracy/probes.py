"""Shared LSP queries for the cross-file agreement benchmark."""
from contextlib import closing, contextmanager
from pathlib import Path
import hashlib
import json
import os
import sys
import time
from urllib.parse import unquote, urlsplit

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent))
sys.path.insert(0, str(HERE.parents[1] / "integration" / "benchmark"))
from bench import Client
from large import initialize, inputs, opened
from projects import PROJECTS, native_options, one_options


def point(root, location):
    return {"textDocument": {"uri": (root / location["path"]).as_uri()},
            "position": {k: location[k] for k in ("line", "character")}}


def relative(root, uri):
    parts = urlsplit(uri)
    if parts.scheme != "file" or parts.netloc not in ("", "localhost"):
        return None
    path = Path(os.path.normpath(unquote(parts.path)))
    if not path.is_relative_to(root):
        return None
    return path.relative_to(root).as_posix()


def bounds(span):
    start, end = [(span[k]["line"], span[k]["character"]) for k in ("start", "end")]
    if start > end or any(type(n) is not int or not 0 <= n < 2**31 for n in (*start, *end)):
        raise ValueError("invalid LSP range")
    return start, end


def location(root, item):
    if not isinstance(item, dict) or ("targetUri" in item) == ("uri" in item):
        raise ValueError("expected one location or link")
    if "targetUri" in item:
        path = relative(root, item["targetUri"])
        first, last = bounds(item["targetRange"])
        start, end = bounds(item["targetSelectionRange"])
        if start < first or end > last:
            raise ValueError("target selection outside target range")
        if "originSelectionRange" in item:
            bounds(item["originSelectionRange"])
    else:
        path = relative(root, item["uri"])
        start, _ = bounds(item["range"])
    return (path, *start) if path is not None else None


def normalized(root, reply, *, include_ranges=False):
    if reply is None:
        reply = []
    if not isinstance(reply, list):
        reply = [reply]
    positions = set()
    ranges = []
    external = malformed = duplicates = 0
    for item in reply:
        try:
            loc = location(root, item)
        except (AttributeError, KeyError, TypeError, ValueError):
            malformed += 1
            continue
        if loc is None:
            external += 1
            continue
        if include_ranges:
            span = item["targetSelectionRange"] if "targetUri" in item else item["range"]
            ranges.append((*loc, span["end"]["line"], span["end"]["character"]))
        if loc in positions:
            duplicates += 1
        positions.add(loc)
    result = {"locations": sorted(positions), "external": external,
              "malformed": malformed, "duplicates": duplicates}
    if include_ranges:
        result["ranges"] = sorted(ranges)
    return result


def range_digest(ranges):
    data = json.dumps(ranges, separators=(",", ":")).encode()
    return hashlib.sha256(data).hexdigest()


def groovy_definition(root, response):
    from groovy_control import declaration
    result = normalized(root, declaration(root, response))
    result["nativeLocations"] = normalized(root, response)["locations"]
    return result


def validate_response(msg):
    if ("result" in msg) == ("error" in msg) or msg.get("jsonrpc") != "2.0" or type(msg["id"]) is not int:
        raise ValueError("invalid JSON-RPC response")
    if "error" in msg:
        err = msg["error"]
        if (not isinstance(err, dict) or type(err.get("code")) is not int
                or not isinstance(err.get("message"), str)):
            raise ValueError("invalid JSON-RPC error")


class Probe(Client):
    hierarchical = False

    def next(self, until):
        msg = super().next(until)
        # A missing result must not become a successful null navigation.
        if "method" not in msg and msg.get("id") == self.serial:
            validate_response(msg)
        return msg

    def ask(self, name, params, limit=12):
        if name == "initialize" and self.native_key:
            params["initializationOptions"] = native_options(self.native_key)
        elif name == "initialize":
            params["initializationOptions"] = {**one_options([self.lang]), **params["initializationOptions"]}
            if self.hierarchical:
                params["capabilities"].setdefault("textDocument", {})["documentSymbol"] = {
                    "hierarchicalDocumentSymbolSupport": True}
        return super().ask(name, params, limit)

    def request(self, method, target, limit, *, include_ranges=False):
        params = dict(target)
        if method == "references":
            params["context"] = {"includeDeclaration": False}
        try:
            response = self.ask("textDocument/" + method, params, limit)
        except TimeoutError:
            self.send(method="$/cancelRequest", params={"id": self.serial})
            return {"locations": [], "error": "timeout"}
        if self.last_error:
            return {"locations": [], "error": "rpc", "code": self.last_error.get("code")}
        if method == "references" and response is not None and not isinstance(response, list):
            return {"locations": [], "malformed": 1, "duplicates": 0, "external": 0}
        if method == "definition" and self.native_key == "gvy":
            return groovy_definition(self.root, response)
        return normalized(self.root, response, include_ranges=include_ranges)

    def open(self, target):
        uri = target["textDocument"]["uri"]
        if uri in self.documents:
            return
        text = (self.root / relative(self.root, uri)).read_text(encoding="utf-8")
        opened(self, target, self.lang, text)
        self.documents.add(uri)

    def release(self, target):
        self.send(method="textDocument/didClose", params={"textDocument": target["textDocument"]})
        self.documents.remove(target["textDocument"]["uri"])

    def ready(self, case, native):
        _, _, _, use, decl = inputs(self.root, case)
        self.open(use)
        expected = (case["target"], decl["position"]["line"], decl["position"]["character"])
        until = time.monotonic() + 150
        while time.monotonic() < until:
            response = self.request("definition", use, max(1, until - time.monotonic()))
            if expected in response["locations"] or not native:
                self.startup_anchor = expected in response["locations"]
                self.release(use)
                return
            time.sleep(0.3)
        raise TimeoutError(f'{self.lang} failed startup probe for {case["symbol"]}')


@contextmanager
def session(root, key, log_dir, binary=None, *, memory=None, hierarchical=False, mode="onDemand", startup_probe=True):
    case = PROJECTS[key]
    lang = case["language"]
    side = "one" if binary else "native"
    command = [str(binary.resolve()), "--stdio"] if binary else case["native"]
    log_dir.mkdir(parents=True, exist_ok=True)
    with (log_dir / f"{key}-{side}.log").open("w") as log:
        with closing(Probe(command, root.resolve(), log, monitor=False)) as client:
            if memory is not None:
                memory.add(client.proc.pid)
                memory.thread.start()
            client.native_key = None if binary else key
            client.lang = lang
            client.hierarchical = hierarchical
            client.documents = set()
            info = initialize(client, lang, side, mode, disable_cache=True)
            if not info or info["capabilities"].get("positionEncoding", "utf-16") != "utf-16":
                raise RuntimeError("server initialization failed or did not negotiate UTF-16")
            if binary and info["capabilities"].get("experimental", {}).get("indexMode") != mode:
                raise RuntimeError(f"{lang}: server did not acknowledge requested indexing mode")
            client.info = info.get("serverInfo", {})
            if startup_probe:
                client.ready(case, native=not binary)
            yield client


def save(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_suffix(".tmp")
    temporary.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    temporary.replace(path)
