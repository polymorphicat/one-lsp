#!/usr/bin/env python3
"""Optional Zig reference comparison in a source-only workspace, outside suite scoring."""
import argparse
import gzip
from hashlib import file_digest, sha256
import json
from pathlib import Path
import re
import shutil
import signal
from tempfile import TemporaryDirectory

HERE = Path(__file__).resolve().parent
PLANS = ("plans", "second")
VERSION = json.loads((HERE.parent / "tools.lock.json").read_bytes())["native"]["zig"][1]
# All files under src/, including non-Zig resources. Hash the sorted path-to-SHA256 map.
SOURCE = "222145ec0574c6b38374a6a21f16c9c39d7a35f75089f202289dda417394c44c"


def checksum(path):
    with path.open("rb") as stream:
        return file_digest(stream, "sha256").hexdigest()


def documents(manifest):
    names = sorted(name for name in manifest if name.endswith(".zig"))
    if sha256(json.dumps(manifest, sort_keys=True).encode()).hexdigest() != SOURCE or len(names) != 41:
        raise ValueError("expected the pinned ZLS src tree")
    return names


def snapshot(root):
    if any((p / "build.zig").exists() for p in (root, *root.parents)):
        raise ValueError("a Zig build file is visible from the temporary workspace")
    manifest = {}
    for path in root.rglob("*"):
        if path.is_symlink() or path.name == "build.zig":
            raise ValueError("unexpected link or build file")
        if path.is_file():
            manifest[path.relative_to(root).as_posix()] = checksum(path)
    documents(manifest)
    return manifest


def position(site):
    return site["path"], site["line"], site["character"]


def locations(reply, names):
    if "error" in reply or any(reply[k] != 0 for k in ("malformed", "external", "duplicates")):
        raise ValueError("invalid Zig response")
    sites = set()
    for path, line, col in reply["locations"]:
        if path not in names or any(type(n) is not int or not 0 <= n < 2**31 for n in (line, col)):
            raise ValueError("invalid source position")
        sites.add((path, line, col))
    if len(sites) != len(reply["locations"]):
        raise ValueError("duplicate reference")
    return sites


def compare(queries, native, one, names):
    totals = {key: dict(native=0, one=0, matched=0, exact=0)
              for key in ("references", "otherFileReferences")}
    differences = []
    for i, (query, left, right) in enumerate(zip(queries, native, one, strict=True)):
        target = position(query["definition"])
        for row in (left, right):
            if locations(row["definition"], names) != {target}:
                raise ValueError(f"query {i} changed definition")
        a, b = (locations(row["references"], names) for row in (left, right))
        if position(query) not in (a & b) or target in (a | b):
            raise ValueError(f"query {i} lost its caller or included its declaration")
        if a != b:
            differences.append({"index": i, "nativeOnly": [list(p) for p in sorted(a - b)],
                                "oneOnly": [list(p) for p in sorted(b - a)]})
        other = {p for p in a | b if p[0] != query["path"]}
        for key, x, y in (("references", a, b), ("otherFileReferences", a & other, b & other)):
            counts = totals[key]
            counts["native"] += len(x)
            counts["one"] += len(y)
            counts["matched"] += len(x & y)
            counts["exact"] += int(x == y)
    return {**totals, "differences": differences}


def archive(trace):
    # Directory traversal order varies across filesystems.
    data = json.dumps(trace, sort_keys=True, separators=(",", ":")).encode()
    return gzip.compress(data, mtime=0)


def summary(raw, plan_bytes, server):
    run = json.loads(gzip.decompress(raw))
    plan = json.loads(plan_bytes)
    names = documents(run["manifest"])
    if (run["opened"] != names or run["planSha256"] != sha256(plan_bytes).hexdigest()
            or run["native"]["version"] != VERSION or run["one"] != server
            or not isinstance(server["version"], str) or not server["version"]
            or any(not re.fullmatch(r"[a-f0-9]{64}", run[key]["sha256"]) for key in ("one", "native"))):
        raise ValueError("Zig input, document set or server changed")
    counts = compare(plan["queries"], run["replies"]["native"], run["replies"]["one"], names)
    return {"seed": plan["seed"], "revision": plan["revision"], "queries": len(plan["queries"]),
            "planSha256": run["planSha256"], "srcSha256": SOURCE, "rawSha256": sha256(raw).hexdigest(),
            "documents": len(names), "native": run["native"], "one": server, **counts}


def verified(folder, server=None):
    """Recompute both summaries without opening either language server."""
    result = {}
    for name in PLANS:
        saved = json.loads((folder / f"{name}.json").read_bytes())
        if server is None:
            server = saved["one"]
        expected = {key: server[key] for key in ("version", "sha256")}
        raw = (folder / f"{name}.json.gz").read_bytes()
        actual = summary(raw, (HERE / name / "zig.json").read_bytes(), expected)
        if actual != saved or (result and actual["native"] != result["plans"]["native"]):
            raise ValueError(f"{name} Zig evidence differs from recorded summary")
        result[name] = actual
    return result


def replay(sources, binary, out):
    from probes import PROJECTS, point, save, session
    from prepare import verify
    from run import describe, validate

    verify("zig", sources / "zig")
    command = PROJECTS["zig"]["native"]
    if command[:2] != ["env", "PATH=/dev/null"] or describe("zig", None)["version"] != VERSION:
        raise ValueError(f"expected ZLS {VERSION} with the Zig compiler hidden")
    native = {"version": VERSION, "sha256": checksum(Path(command[2]))}
    one = describe("zig", binary)
    one = {k: one[k] for k in ("version", "sha256")}
    with TemporaryDirectory() as directory:
        root = Path(directory).resolve()
        shutil.copytree(sources / "zig" / "src", root / "src", symlinks=True)
        manifest = snapshot(root)
        names = documents(manifest)
        for name in PLANS:
            data = (HERE / name / "zig.json").read_bytes()
            plan = json.loads(data)
            validate(root, "zig", plan)
            replies = {}
            for side, path in (("native", None), ("one", binary)):
                with session(root, "zig", out / "logs" / name, path) as client:
                    for file in names:
                        client.open(point(root, dict(path=file, line=0, character=0)))
                    if not client.startup_anchor or len(client.documents) != len(names):
                        raise ValueError("incomplete Zig workspace")
                    rows = []
                    for q in plan["queries"]:
                        target = point(root, q)
                        rows.append({m: client.request(m, target, 120) for m in ("definition", "references")})
                    replies[side] = rows
                snapshot(root)
            trace = {"one": one, "native": native, "opened": names, "manifest": manifest,
                     "planSha256": sha256(data).hexdigest(), "replies": replies}
            raw = archive(trace)
            (out / f"{name}.json.gz").write_bytes(raw)
            save(out / f"{name}.json", summary(raw, data, one))


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--sources", type=Path)
    cli.add_argument("--one-lsp", type=Path)
    cli.add_argument("--out", type=Path, required=True)
    cli.add_argument("--verify-only", action="store_true")
    args = cli.parse_args()
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    if not args.verify_only:
        if not args.sources or not args.one_lsp:
            cli.error("--sources and --one-lsp are required to replay")
        replay(args.sources, args.one_lsp, args.out)
    results = verified(args.out)
    if args.one_lsp and checksum(args.one_lsp) != results["plans"]["one"]["sha256"]:
        raise ValueError("One LSP binary changed")
    for label, result in results.items():
        print(label, result["seed"], result["references"], result["otherFileReferences"])
