"""Direct LSP probes against full, pinned upstream source trees. No editor or writes to source."""
import argparse
import contextlib
import json
import os
import signal
import statistics
import threading
import time
from pathlib import Path

from bench import Client, elapsed, matches, now

HERE = Path(__file__).resolve().parent
CASES = json.loads((HERE / "large_cases.json").read_text())
NATIVE = json.loads((HERE / "native.json").read_text())


def inputs(root, case):
    def read(key, lineno):
        path = root / case[key]
        text = path.read_text(encoding="utf-8")
        line = case[lineno] - 1
        s = text.split("\n")[line]
        if key == "caller":
            # e.g. let start_index = block::start_index(slot_index)
            col = s.index(case["original"]) + case["original"].index(case["symbol"])
        else:
            col = s.index(case["symbol"])
        return text, {
            "textDocument": {"uri": path.as_uri()},
            "position": {"line": line, "character": len(s[:col].encode("utf-16-le")) // 2},
        }
    original, use = read("caller", "callLine")
    definition, decl = read("target", "defLine")
    lines = original.splitlines(keepends=True)
    i = use["position"]["line"]
    if lines[i].count(case["original"]) != 1:
        raise ValueError(f"Wrong revision of {case['caller']}")
    lines[i] = lines[i].replace(case["original"], case.get("mutant", case["original"]))
    return original, "".join(lines), definition, use, decl


def opened(c, point, lang, text, version=1):
    c.send(method="textDocument/didOpen", params={"textDocument": {
        **point["textDocument"], "languageId": lang, "text": text, "version": version,
    }})


def changed(c, point, version, text):
    c.latest.pop(point["textDocument"]["uri"], None)
    c.send(method="textDocument/didChange", params={
        "textDocument": {**point["textDocument"], "version": version},
        "contentChanges": [{"text": text}],
    })


def initialize(c, lang, side, mode, langs=None, extra_roots=(), *, editing=False, disable_cache=False):
    opts = {}
    if side == "one":
        opts = {"languages": langs or [lang], "indexMode": mode, "status": True, "indexStatusVersion": 1}
        if disable_cache:
            opts["disableIndexCache"] = True
    elif editing and lang in ("typescript", "javascript"):
        # Request semantic completions even when the project is still loading.
        opts = {"tsserver": {"useSyntaxServer": "never"}}
    elif lang == "php" and "XDG_CACHE_HOME" in os.environ:
        opts = {"storagePath": os.environ["XDG_CACHE_HOME"]}
    elif lang in ("c", "cpp"):
        opts = {"fallbackFlags": [
            "-I" + str(c.root), "-I" + str(c.root / "include"), "-I" + str(c.root / "lib"),
            *(["-I" + str(c.root / "test/gtest")] if editing and lang == "cpp" else []),
            *(["-std=c17", "-Werror=int-conversion", "-DBUILDING_LIBCURL"] if lang == "c" else ["-std=c++17"]),
        ]}
    elif lang == "rust":
        opts = {"diagnostics": {"experimental": {"enable": True}}, "checkOnSave": False,
                "cargo": {"buildScripts": {"enable": False}}, "procMacro": {"enable": False}}
        if os.environ.get("RUST_SRC_PATH"):
            opts["cargo"]["sysrootSrc"] = os.environ["RUST_SRC_PATH"]
    elif lang == "java":
        opts = {"settings": {"java": {"import": {"gradle": {"enabled": False}, "maven": {"enabled": False}},
                                       "autobuild": {"enabled": False}}}}
    info = c.ask("initialize", {
        "processId": os.getpid(), "rootUri": c.root.as_uri(), "rootPath": str(c.root),
        "workspaceFolders": [c.folder, *({"uri": path.as_uri(), "name": path.name} for path in extra_roots)],
        "initializationOptions": opts,
        "capabilities": {
            "workspace": {"workspaceFolders": True, "diagnostics": {"refreshSupport": True}},
            "window": {"workDoneProgress": True}, "general": {"positionEncodings": ["utf-16"]},
            "textDocument": {**({"completion": {"completionItem": {"snippetSupport": True}}, "formatting": {}} if editing else {}),
                             "diagnostic": {}, "publishDiagnostics": {"versionSupport": True},
                             "references": {}, "definition": {"linkSupport": lang == "php"}},
        },
    }, 180)
    c.send(method="initialized", params={})
    return info


def state(c):
    status = c.ask("oneLsp/status", {}, 120)
    out = {key: status[key] for key in (
        "discovered", "loaded", "failed", "files", "rustHeapBytes", "rustAnalysis", "sharedIndex"
    ) if key in status}
    out["rssMiB"] = round(status["memoryBytes"] / 2**20, 2)
    out["cache"] = status["cache"].get("files")
    return out


def errors_at(items, line):
    return [d for d in items if d.get("severity", 1) == 1 and d["range"]["start"]["line"] == line]


def type_errors(items):
    return [d for d in items if any(term in d["message"].lower() for term in (
        "type", "expected", "required:", "incompatible", "convert", "assign", "argument",
        "cannot use", "no matching", "mismatch", "not applicable", "parameter of",
    )) and str(d.get("code", "")) not in {"E0425", "E0433", "2307", "TS2307", "UNRESOLVED_REFERENCE"}]


def diagnostic(c, use, pull, version, wait, want=None):
    uri = use["textDocument"]["uri"]
    until = now() + wait
    last = None
    while now() < until:
        if pull:
            resp = c.ask("textDocument/diagnostic", {"textDocument": use["textDocument"]}, wait)
            if not resp or "items" not in resp:
                return last
            ds = resp["items"]
        else:
            while uri not in c.latest:
                try:
                    c.next(until)
                except TimeoutError:
                    return last
            resp = c.latest.pop(uri)
            if resp.get("version") not in (None, version):
                continue
            ds = resp["diagnostics"]
        errors = errors_at(ds, use["position"]["line"])
        last = {
            "fileErrors": sum(d.get("severity", 1) == 1 for d in ds),
            "lineErrors": len(errors),
            "types": [str(d.get("code", "")) for d in type_errors(errors)],
            "versioned": resp.get("version") is not None,
            **({"analysis": resp["oneLsp"]} if "oneLsp" in resp else {}),
        }
        if pull or want is None or (want and last["types"]) or (not want and not errors):
            return last
    return last


def checkpoint(c, row, phase):
    c.sample.measure()
    row[phase + "PeakMiB"] = round(c.sample.peak / 2**20, 2)
    if row["side"] == "one":
        row[phase] = state(c)
    print(row["project"], row["side"], phase, row.get(phase, {}).get("loaded"),
          row[phase+"PeakMiB"], row.get(phase+"Ms"), flush=True)


def probe(c, row, case, data, push_wait):
    lang = case["language"]
    original, mutant, definition, use, decl = data
    one = row["side"] == "one"
    info = initialize(c, lang, row["side"], row["mode"])
    row["initMs"] = elapsed(c.start)
    row["serverVersion"] = info.get("serverInfo", {}).get("version")
    pull = info["capabilities"].get("diagnosticProvider") not in (False, None)
    row["diagnosticMode"] = "pull" if pull else "push"
    opened(c, use, lang, original)
    deadline = now() + 60
    row["attempts"] = 0
    while True:
        row["attempts"] += 1
        result = c.ask("textDocument/definition", use, 100)
        if matches(result, decl):
            row["firstHit"] = True
            break
        row["firstHit"] = False
        if one or now() >= deadline:
            break
        time.sleep(0.4)
    row["firstMs"] = elapsed(c.start)
    checkpoint(c, row, "first")
    warm = []
    for _ in range(5):
        t = now()
        if matches(c.ask("textDocument/definition", use, 90), decl):
            warm.append(elapsed(t))
    row["warmHits"] = len(warm)
    if len(warm) == 5:
        row["warmMs"] = statistics.median(warm)
    for version, name, content in [(1, "original", original), (2, "broken", mutant), (3, "restored", original)]:
        t = now()
        if version > 1:
            changed(c, use, version, content)
        d = diagnostic(c, use, pull, version, 90 if pull else push_wait, None if version == 1 else version == 2)
        row[name] = d
        row[name + "Ms"] = elapsed(t)
    row["errorHit"] = bool(row["original"] and not row["original"]["lineErrors"]
                           and row["broken"] and row["broken"]["types"])
    row["clearHit"] = bool(row["errorHit"] and row["restored"] and not row["restored"]["lineErrors"])
    checkpoint(c, row, "diagnostics")
    # Use an open declaration so native servers that restrict queries to open
    # buffers receive the same inputs. A hit must contain the real caller.
    opened(c, decl, lang, definition)
    t = now()
    refs = c.ask("textDocument/references", {**decl, "context": {"includeDeclaration": False}}, 240)
    row["referencesMs"] = elapsed(t)
    row["referencesHit"] = matches(refs, use)
    row["refCount"] = len(refs or [])
    checkpoint(c, row, "references")
    for p in (use, decl):
        c.send(method="textDocument/didClose", params={"textDocument": p["textDocument"]})
    if one:
        row["buffersClosed"] = state(c)


@contextlib.contextmanager
def budget(c, row):
    done = threading.Event()

    def monitor():
        while not done.wait(0.25):
            if c.sample.peak > 10 * 2**30 or now() - c.start > 450:
                row["limit"] = "10 GiB or 450 s"
                with contextlib.suppress(ProcessLookupError):
                    os.killpg(c.proc.pid, signal.SIGKILL)
                break
    thread = threading.Thread(target=monitor, daemon=True)
    thread.start()
    try:
        yield
    finally:
        done.set()
        thread.join()


def run(root, name, case, work, side, binary, mode, trial, push_wait):
    data = inputs(root, case)
    work.mkdir()
    row = {"project": name, "language": case["language"], "revision": case["revision"],
           "trial": trial, "side": side, "mode": mode if side == "one" else "native"}
    os.environ["ONE_LSP_INDEX_CACHE"] = str(work / "cache")
    command = [str(binary), "--stdio"] if side == "one" else [
        part.replace("{state}", str(work / "state")) for part in NATIVE[case["language"]]
    ]
    with (work / "stderr.log").open("wb") as log:
        c = Client(command, root, log)
        try:
            with budget(c, row):
                probe(c, row, case, data, push_wait)
        except (OSError, EOFError, TimeoutError, ValueError, KeyError, TypeError) as ex:
            row["failure"] = type(ex).__name__
        finally:
            c.close()
    row.update(peakMiB=round(c.sample.peak / 2**20, 2), maxProcesses=c.sample.count,
               cpuMs=round(sum(c.sample.cpu.values()) * 1000))
    return row


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--sources", required=True, type=Path)
    parser.add_argument("--one", required=True, type=Path)
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--sides", nargs="+", choices=["one", "native"], default=["one"])
    parser.add_argument("--mode", choices=["onDemand", "preload"], default="onDemand")
    parser.add_argument("--rounds", type=int, default=1)
    parser.add_argument("--push-wait", type=int, default=16, help="seconds per diagnostic push")
    parser.add_argument("--projects", nargs="+", choices=[*CASES, "sync"], default=list(CASES))
    args = parser.parse_args()
    if args.rounds < 1 or args.push_wait < 1:
        parser.error("rounds and push-wait must be positive")
    if len(args.projects) != len(set(args.projects)) or len(args.sides) != len(set(args.sides)):
        parser.error("specify each project and side at most once")
    out = args.out.resolve()
    out.mkdir(parents=True, exist_ok=False)
    with (out / "results.jsonl").open("x") as rows:
        for n in range(1, args.rounds + 1):
            for name in args.projects:
                case = CASES["rs" if name == "sync" else name]
                for side in args.sides if n % 2 else reversed(args.sides):
                    row = run(args.sources.resolve() / name, name, case, out / f"{name}-{side}-{n}",
                              side, args.one.resolve(), args.mode, n, args.push_wait)
                    print(json.dumps(row, ensure_ascii=False), file=rows, flush=True)
                    print(name, side, n, "hit:", [row.get(k) for k in ("firstHit", "errorHit", "clearHit",
                          "referencesHit")], row.get("failure", ""), row["peakMiB"], flush=True)


if __name__ == "__main__":
    main()
