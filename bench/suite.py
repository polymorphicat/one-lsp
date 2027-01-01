#!/usr/bin/env python3
"""Reproduce the standard report on Linux. Editor and project execution are unnecessary."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import signal
import subprocess
import sys

import psutil
from projects import PROJECTS
from navigation.contracts import MODES, SESSIONS

HERE = Path(__file__).resolve().parent
ALL = list(PROJECTS)
GROUPS = [ALL[:4], ALL[4:]]
PINS = json.loads((HERE / "tools.lock.json").read_bytes())
PHASES = ["prepare", "native", "contracts", "jumps", "workspaces", "alternatives", "soak", "one", "reverse", "strict", "performance", "report"]


def output(command):
    return subprocess.check_output(command, timeout=45, text=True, cwd=HERE).strip().splitlines()[0]


def version_info():
    found = {
        "python": platform.python_version(),
        "psutil": psutil.__version__,
        "node": output(["node", "--version"]),
        "go": output(["go", "version"]).split()[2],
        "rustc": output(["rustc", "--version"]).split()[1],
        "zig": output(["zig", "version"]),
        "typescript": output(["tsc", "--version"]).split()[1],
    }
    for key, value in found.items():
        if value != PINS[key]:
            raise ValueError(f"{key} version {value}, expected {PINS[key]}")
    found["native"] = {}
    for key, settings in PROJECTS.items():
        name, version = PINS["native"][key]
        value = output(settings["version"])
        if not re.search(r"(?<![\w.])" + re.escape(version) + r"(?![\w.])", value):
            raise ValueError(f"{name}: expected {version}, got {value}")
        found["native"][key] = value
    return found


def cgroup_limit(name):
    file = Path("/sys/fs/cgroup") / name
    if not file.is_file():
        return None
    values = file.read_text().split()
    if not values or values[0] == "max":
        return None
    return int(values[0]) if len(values) == 1 else int(values[0]) / int(values[1])


def machine():
    model = next((line.split(":", 1)[1].strip() for line in Path("/proc/cpuinfo").read_text().splitlines()
                  if line.startswith(("model name", "Hardware"))), platform.machine())
    return {
        "platform": platform.system(), "arch": platform.machine(), "kernel": platform.release(),
        "distribution": platform.freedesktop_os_release()["PRETTY_NAME"],
        "cpu": model, "affinity": len(os.sched_getaffinity(0)), "cpuQuota": cgroup_limit("cpu.max"),
        "memoryBytes": psutil.virtual_memory().total, "memoryQuota": cgroup_limit("memory.max"),
    }


def execute(command, seconds, env):
    # End the whole child group on timeout. LSP workers are never reused across trials.
    child = subprocess.Popen(command, cwd=HERE.parent, env=env, start_new_session=True)
    try:
        if child.wait(timeout=seconds):
            raise RuntimeError(f"failed: {Path(command[0]).name} exited {child.returncode}")
    except BaseException:
        if child.poll() is None:
            try:
                os.killpg(child.pid, signal.SIGTERM)
                child.wait(timeout=15)
            except subprocess.TimeoutExpired:
                os.killpg(child.pid, signal.SIGKILL)
                child.wait(timeout=5)
            except ProcessLookupError:
                pass
        raise


def navigation(invoke, select, binary, sources, output):
    for name, plans in [("", "plans"), ("second", "second")]:
        folder = output / name
        accuracy = folder / "accuracy"
        common = ["--sources", sources, "--plans", HERE / "accuracy" / plans]
        # Measure memory on the first workload only. Every lookup is scored
        # against the corresponding native sample and each server starts fresh.
        rss = [] if name else ["--rss"]
        if "native" in select:
            invoke("accuracy/run.py", *common, "--out", accuracy, "--side", "native", *rss)
            invoke("accuracy/run.py", *common, "--out", accuracy / "lua-path",
                   "--side", "native", "--projects", "lua", "--lua-path")
        if "one" in select:
            invoke("accuracy/run.py", *common, "--out", accuracy, "--side", "one",
                   "--one-lsp", binary, *rss)
            invoke("accuracy/run.py", *common, "--out", accuracy, "--side", "score")
        if "reverse" in select:
            for projects, extra in [([k for k in ALL if k != "gvy"], []), (["gvy"], ["--roundtrip", binary])]:
                invoke("accuracy/reverse.py", *common, "--out", accuracy, "--projects", *projects,
                       "--one-lsp", binary, *extra, limit=14400)
        if "strict" in select:
            for mode, flags in [("close", []), ("retain", ["--retain"])]:
                invoke("accuracy/strict.py", *common, "--out", folder / "strict" / mode,
                       "--one-lsp", binary, *flags, limit=18000)
            for check in ("outline", "search"):
                invoke(f"accuracy/{check}.py", *common, "--out", folder / check, "--one-lsp", binary)


def run(args):
    select = set(args.phase or PHASES)
    out, sources = args.out.resolve(), args.sources.resolve()
    if sources == out or out.is_relative_to(sources):
        raise ValueError("write results outside the input trees")
    out.mkdir(parents=True, exist_ok=True)
    env = {**os.environ, "DART_SUPPRESS_ANALYTICS": "1", "CI": "true", "GOTOOLCHAIN": "local"}
    env.pop("GOWORK", None)
    env.setdefault("GOMAXPROCS", "4")
    py = [sys.executable, "-B"]

    def invoke(script, *argv, limit=7200):
        execute([*py, HERE / script, *argv], limit, env)

    if "prepare" in select:
        invoke("prepare.py", "--sources", sources, "--extended", *(["--verify-only"] if args.offline else []))
        if not args.offline:
            execute(["cargo", "fetch", "--locked", "--manifest-path", sources / "rs/Cargo.toml"], 900, env)
    elif select - {"report"}:
        invoke("prepare.py", "--verify-only", "--sources", sources)

    needs_one = select.intersection({"one", "performance", "contracts", "jumps", "workspaces", "alternatives", "soak", "strict", "reverse"})
    binary = args.one_lsp.resolve() if args.one_lsp else out / "bin/one-lsp"
    if needs_one and not args.one_lsp:
        execute([HERE.parent / "scripts/build-server.sh", binary.parent], 3600,
                {**env, "ONE_LSP_RUST": "1", "ONE_LSP_RUSTC": "0"})
    env.update(CARGO_NET_OFFLINE="true", GOPROXY="off")
    if needs_one or "native" in select:
        versions = version_info()
        if needs_one:
            with binary.open("rb") as file:
                digest = hashlib.file_digest(file, "sha256").hexdigest()
            meta = {"host": {**machine(), "goMaxProcs": int(env["GOMAXPROCS"])}, "tools": versions, "one": {
                "revision": args.revision or output(["git", "rev-parse", "HEAD"]),
                "version": output([binary, "--version"]),
                "sha256": digest,
            }, "repetitions": args.repetitions}
            previous = out / "environment.json"
            if previous.exists() and json.loads(previous.read_text()) != meta:
                raise ValueError("environment changed. Keep the old results and choose a fresh --out")
            previous.write_text(json.dumps(meta, indent=2) + "\n")
    if "contracts" in select:
        invoke("contracts.py", "--one-lsp", binary, "--out", out / "contracts", "--rounds", "120")
    if "jumps" in select:
        for kind, archive in SESSIONS.items():
            for mode in MODES:
                invoke("navigation/replay.py", "--one-lsp", binary, "--mode", mode,
                       "--session", kind, "--out", out / archive / mode, "--require-all", "--fresh")
    if "workspaces" in select:
        invoke("navigation/workspaces.py", "--sources", sources, "--one-lsp", binary,
               "--out", out / "workspaces", limit=18000)
    if "alternatives" in select:
        invoke("navigation/replay_alternatives.py", "--sources", sources, "--one-lsp", binary,
               "--out", out / "alternatives", "--require-all")
        invoke("navigation/replay_alternatives.py", "--sources", sources, "--one-lsp", binary,
               "--out", out / "alternatives/receivers", "--require-all", "--receivers")
    if "soak" in select:
        invoke("contracts.py", "--one-lsp", binary, "--out", out / "soak",
               "--rounds", "12000", "--distinct-edits")
        invoke("contracts.py", "--one-lsp", binary, "--out", out / "long-soak",
               "--rounds", "120000", "--distinct-edits", "--languages", "typescript", "rust")
    navigation(invoke, select, binary, sources, out)
    if "strict" in select:
        invoke("performance/verify_symbols.py", "--sources", sources,
               "--one-lsp", binary, "--out", out / "symbol-targets", "--projects", "ts", "rs", "lua")
    if "performance" in select:
        for i in range(1, args.repetitions + 1):
            for side in (["one", "native"] if i % 2 else ["native", "one"]):
                for mode, projects in [("single", ALL), *(("mixed", group) for group in GROUPS)]:
                    invoke("performance/run.py", "--sources", sources, "--one-lsp", binary,
                           "--out", out / "performance" / str(i), "--side", side, "--projects", *projects,
                           "--mode", mode, limit=21600)
    if "report" in select:
        invoke("report.py", "--results", out)
        print(f"Results: {out / 'REPORT.md'}")


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--one-lsp", type=Path, help="use this local binary instead of building")
    cli.add_argument("--revision", help="Git revision for an explicitly supplied binary")
    cli.add_argument("--out", required=True, type=Path)
    cli.add_argument("--sources", type=Path, default=HERE.parent / "build/bench-inputs")
    cli.add_argument("--repetitions", type=int, default=3, choices=range(1, 11))
    cli.add_argument("--phase", nargs="+", choices=PHASES, help="run only the selected stages")
    cli.add_argument("--offline", action="store_true", help="require fetched inputs and Cargo dependencies")
    args = cli.parse_args()
    if args.offline and args.phase and "prepare" in args.phase and not args.sources.exists():
        cli.error("fetch the inputs before requesting offline preparation")
    if args.revision and (not args.one_lsp or not re.fullmatch(r"(?:[0-9a-f]{40}|[0-9a-f]{64})", args.revision)):
        cli.error("--revision requires --one-lsp and a full Git object ID")
    run(args)


if __name__ == "__main__":
    main()
