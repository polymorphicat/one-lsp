"""Pick seeded cross-file call sites with a native server, before querying One LSP."""
from collections import Counter
from hashlib import sha256
from heapq import nsmallest
from pathlib import Path
import argparse
import re
import signal
import subprocess

from probes import PROJECTS, point, save, session

SEED = 20261231
CALL = re.compile(r"\b([a-zA-Z_]\w*)[ \t]*(?=\()", re.ASCII)
KEYWORDS = set("if for while return switch match catch with try import type func fn def class function except throw new super self assert print".split())
DECL = re.compile(r"\b(?:func|fn|def|class|function)\s+$")


def go_suffixes():
    platforms = subprocess.check_output(["go", "tool", "dist", "list"], timeout=15, text=True)
    return {part for pair in platforms.splitlines() for part in pair.split("/")}


def generated_or_constrained(file, text, suffixes):
    # Avoid changing a gopls session's target OS when a Windows-only file is opened.
    head = text[:4096]
    suffix = file.stem.removesuffix("_test").split("_")[1:]
    return (("DO NOT EDIT" in head and "Code generated" in head)
            or bool(re.search(r"^//(?:go:build| ?\+build) ", head, re.MULTILINE))
            or bool(suffix and suffix[-1] in suffixes))


def candidates(root, key, seed):
    suffixes = go_suffixes() if key == "go" else set()
    for scope in PROJECTS[key]["scopes"]:
        for file in (root / scope).rglob("*" + PROJECTS[key]["extension"]):
            if file.is_symlink() or file.name.endswith(".d.ts"):
                continue
            path = file.relative_to(root).as_posix()
            text = file.read_text(encoding="utf-8")
            if key == "go" and generated_or_constrained(file, text, suffixes):
                continue
            for line, code in enumerate(text.split("\n")):
                if code.lstrip().startswith(("#", "//", "/*", "*")):
                    continue
                for match in CALL.finditer(code):
                    symbol = match[1]
                    prefix = code[:match.start()]
                    if symbol in KEYWORDS or DECL.search(prefix):
                        continue
                    character = len(prefix.encode("utf-16-le")) // 2
                    order = f"{seed}/{key}/{path}/{line}/{character}".encode()
                    yield sha256(order).digest(), path, line, character, symbol


def rejected(reply, path, seen):
    if "error" in reply:
        return reply["error"]
    if reply.get("malformed"):
        return "malformed"
    if reply.get("external"):
        return "external"
    locations = reply["locations"]
    if not locations:
        return "unresolved"
    if len(locations) != 1:
        return "ambiguous"
    if locations[0][0] == path:
        return "sameFile"
    if locations[0] in seen:
        return "duplicate"
    return None


def build(args):
    key = args.project
    root = (args.sources / key).resolve()
    order = nsmallest(args.limit, candidates(root, key, args.seed))
    print(f"{key}: ranked {len(order)} candidate positions", flush=True)
    seen = set()
    counts = Counter()
    case = PROJECTS[key]
    queries = []
    result = {"repo": case["repo"], "revision": case["revision"], "language": case["language"],
              "seed": args.seed, "requested": args.count, "limit": args.limit, "rejected": counts,
              "queries": queries}
    with session(root, key, args.out / "logs") as client:
        for _, path, line, character, symbol in order:
            query = {"path": path, "line": line, "character": character, "symbol": symbol}
            target = point(root, query)
            client.open(target)
            reply = client.request("definition", target, args.timeout)
            client.release(target)
            reason = rejected(reply, path, seen)
            if reason:
                counts[reason] += 1
                continue
            loc = reply["locations"][0]
            seen.add(loc)
            query["definition"] = dict(zip(("path", "line", "character"), loc))
            queries.append(query)
            if len(queries) == 1 or len(queries) % 10 == 0 or len(queries) == args.count:
                print(f"{key}: {len(queries)} selected, {sum(counts.values())} excluded", flush=True)
                save(args.out / "plans" / f"{key}.json", result)
            if len(queries) == args.count:
                return
    raise RuntimeError(f"only {len(queries)} eligible targets in the first {len(order)} candidates")


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("project", choices=PROJECTS)
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--seed", type=int, default=SEED)
    parser.add_argument("--count", type=int, default=100)
    parser.add_argument("--limit", type=int, default=5000)
    parser.add_argument("--timeout", type=float, default=60)
    build(parser.parse_args())
