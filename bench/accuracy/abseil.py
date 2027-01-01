#!/usr/bin/env python3
"""Replay fixed C++17 call sites with bare and independently measured inputs."""
import argparse
from contextlib import closing, contextmanager
import hashlib
from itertools import groupby
import json
from pathlib import Path
import subprocess
import sys
from tempfile import TemporaryDirectory
from time import monotonic

from probes import HERE, Client, Probe, initialize, opened, point, save
from large import changed
from strict import exercise
from supplement import (MODES, abseil_ok, abseil_profile, abseil_score, abseil_stages,
                        check_environment, check_native)
from verification import assess, exact

PLAN = HERE / "extras" / "abseil.json"
CLANGD = ["clangd", "--background-index=false", "--enable-config=false", "-j=1",
          "--pch-storage=memory", "--log=error"]


class CppProbe(Probe):
    lang = "cpp"
    native_key = None

    def ask(self, name, params, limit=25):
        if name == "initialize":
            params["initializationOptions"]["fallbackFlags"] = ["-I" + str(self.root), *self.flags[1:]]
            if self.collect_regions:
                params["capabilities"]["textDocument"]["inactiveRegionsCapabilities"] = {"inactiveRegions": True}
        # The main suite's Probe pins onDemand. Preserve initialize's actual mode.
        return Client.ask(self, name, params, limit)

    def next(self, until):
        message = super().next(until)
        if message.get("method") == "textDocument/inactiveRegions":
            params = message["params"]
            self.regions[params["textDocument"]["uri"]] = params["regions"]
        return message

    def symbols(self, at, timeout):
        result = self.ask("textDocument/documentSymbol", {"textDocument": at["textDocument"]}, timeout)
        if self.last_error or not isinstance(result, list):
            raise RuntimeError("expected a clangd document outline")
        return result


def checksum(file):
    with file.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def verify(root, plan, profile):
    if plan["sha"].keys() & profile["sha"].keys():
        raise ValueError("profile cannot change original source digests")
    files = plan["sha"] | profile["sha"]
    for name, sha in files.items():
        if checksum(root / name) != sha:
            raise ValueError(f"unexpected source at {name}")
    for query in plan["queries"]:
        x = query["definition"]
        if x["path"] == query["path"] or not {x["path"], query["path"]} <= plan["sha"].keys():
            raise ValueError("expected a pinned cross-file query")
    for index, pair in profile["bodies"].items():
        q = plan["queries"][int(index)]
        if int(index) in profile["inactive"] or q["definition"] not in pair.values():
            raise ValueError("expected a pinned target from an active call")
        for loc in pair.values():
            if loc["path"] not in files or loc["path"] == q["path"]:
                raise ValueError("expected a pinned cross-file body and declaration")
    if not set(profile["classControl"].values()) <= files.keys():
        raise ValueError("expected a pinned constructor control")


@contextmanager
def session(root, flags, command=CLANGD, mode="native", *, regions=False):
    with closing(CppProbe(command, root, sys.stderr, monitor=False)) as c:
        c.documents, c.flags = set(), flags
        c.regions, c.collect_regions = {}, regions
        side = "native" if mode == "native" else "one"
        info = initialize(c, "cpp", side, mode, disable_cache=True)
        if not info or info["capabilities"].get("positionEncoding", "utf-16") != "utf-16":
            raise RuntimeError("expected UTF-16 positions")
        if regions and not info["capabilities"].get("inactiveRegionsProvider"):
            raise RuntimeError("expected clangd inactiveRegions support")
        c.info = info
        yield c


def condition(option, functions):
    name, _, value = option[2:].partition("=")
    if option.startswith("-U"):
        return f"!defined({name})"
    if name.endswith("(x)"):
        return f"defined({name.removesuffix('(x)')})"
    for prefix, function in functions.items():
        if name.startswith(prefix):
            return f"defined({function}) && ({function}({name[len(prefix):]}) == {value})"
    return f"defined({name}) && ({name} == {value})"


def measure(plan, profile, timeout):
    # Never pass the proposed extra flags or include any project headers in these probes.
    flags = profile["extraFlags"]
    functions = {flag.partition("=")[2].removesuffix("##x"): flag[2:].partition("(")[0]
                 for flag in flags if flag.endswith("##x")}
    symbols = {}
    with TemporaryDirectory() as directory, session(Path(directory).resolve(), plan["flags"]) as c:
        for stage, indices in abseil_stages(profile).items():
            source = "" if stage == "initial" else "#include <version>\n#include <string_view>\n"
            for i in indices:
                source += (f"#if {condition(flags[i], functions)}\nint observed_{i};\n"
                           f"#else\nint unexpected_{i};\n#endif\n")
            at = point(c.root, dict(path=f"{stage}.cc", line=0, character=0))
            opened(c, at, "cpp", source)
            symbols[stage] = sorted(item["name"] for item in c.symbols(at, timeout))
        return {"compiler": c.info["serverInfo"], "flags": plan["flags"], "extraFlags": flags,
                "symbols": symbols}


def overlay(c, query, path, timeout, *, native=False):
    call = point(c.root, query)
    body = point(c.root, dict(path=path, line=0, character=0))

    def lookup():
        return {k: c.request(k, call, timeout) for k in ("definition", "declaration")}

    c.open(call)
    record = {"initial": lookup()} if native else {}
    c.open(body)
    original = (c.root / path).read_text(encoding="utf-8")
    for version, (step, text) in enumerate((("opened", original), ("removed", ""), ("restored", original)), 1):
        if version > 1:
            changed(c, body, version, text)
        # Wait for clangd to index the current unsaved version of the separate body.
        if native and bool(c.symbols(body, timeout)) != bool(text):
            raise RuntimeError(f"unexpected outline after {step}")
        record[step] = lookup()
    c.release(body)
    c.release(call)
    return record


def body_paths(profile):
    return {i: pair["definition"]["path"] for i, pair in profile["bodies"].items()}


def native(root, plan, profile, timeout):
    version = subprocess.check_output(["clangd", "--version"], timeout=10, text=True).splitlines()[0]
    if version != plan["version"]:
        raise ValueError("expected " + plan["version"])
    rows, regions = [], {}
    # Fresh per caller to expose the effect of previously visited translation units.
    for path, subset in groupby(plan["queries"], lambda item: item["path"]):
        with session(root, plan["flags"], regions=True) as c:
            for q in subset:
                at = point(root, q)
                c.open(at)
                rows.append(c.request("definition", at, timeout))
                if path not in regions:
                    uri = at["textDocument"]["uri"]
                    until = monotonic() + timeout
                    while uri not in c.regions:
                        c.next(until)
                    regions[path] = c.regions[uri]
                c.release(at)
    overlays = {}
    for index, path in (body_paths(profile) | profile["classControl"]).items():
        with session(root, plan["flags"]) as c:
            overlays[index] = overlay(c, plan["queries"][int(index)], path, timeout, native=True)
    return {"version": version, "inactiveRegions": regions, "overlay": overlays, "replies": rows}


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--root", type=Path, required=True)
    cli.add_argument("--one-lsp", type=Path, help="run both profiles and both loading modes")
    cli.add_argument("--out", type=Path, required=True)
    cli.add_argument("--native", action="store_true", help="run fresh clangd sessions per translation unit")
    cli.add_argument("--require-all", action="store_true", help="require exact replies with bare flags too")
    cli.add_argument("--timeout", type=int, default=90, help="seconds per navigation or outline request")
    args = cli.parse_args()
    if not (args.native or args.one_lsp) or args.timeout <= 0:
        cli.error("specify --native or --one-lsp and a positive timeout")
    plan, profile = json.loads(PLAN.read_bytes()), abseil_profile()
    root = args.root.resolve()
    verify(root, plan, profile)
    queries = plan["queries"]
    common = {"planSha256": checksum(PLAN), "revision": plan["revision"], "profileSha256": profile["profileSha256"]}
    evidence = measure(plan, profile, args.timeout)
    save(args.out / "environment.json", evidence)
    check_environment(plan, profile, evidence)
    print(f"confirmed {len(profile['extraFlags'])} independent inputs", flush=True)
    if args.native:
        record = native(root, plan, profile, args.timeout)
        drift = [i for i, (q, row) in enumerate(zip(queries, record["replies"], strict=True))
                 if not exact(row, q["definition"])]
        save(args.out / "native.json", {**common, **record, "drift": drift})
        check_native(plan, profile, record)
        print(f"native verified {len(queries) - len(drift)} / {len(queries)}, changed indices {drift}", flush=True)
    failed = False
    if args.one_lsp:
        binary = checksum(args.one_lsp)
        for prefix, extra in (("", []), ("measured-", profile["extraFlags"])):
            baseline, flags = None, plan["flags"] + extra
            for mode in MODES:
                with session(root, flags, [str(args.one_lsp.resolve()), "--stdio"], mode) as c:
                    rows = [exercise(c, query, i, args.timeout) for i, query in enumerate(queries)]
                    overlays = {i: overlay(c, queries[int(i)], path, args.timeout)
                                for i, path in body_paths(profile).items()}
                counts = assess(queries, rows)
                score = abseil_score(queries, profile, rows, overlays)
                save(args.out / f"{prefix}{mode}.json", {**common, "mode": mode, "binary": binary, "flags": flags,
                                                       "summary": counts, "score": score, "replies": rows,
                                                       "overlay": overlays})
                print(prefix + mode, score, flush=True)
                if not abseil_ok(score, args.require_all or bool(extra)):
                    failed = True
                if baseline is not None and (rows, overlays) != baseline:
                    failed = True
                baseline = rows, overlays
        if binary != checksum(args.one_lsp):
            raise ValueError("server binary changed during replay")
    verify(root, plan, profile)
    return int(failed)


if __name__ == "__main__":
    sys.exit(main())
