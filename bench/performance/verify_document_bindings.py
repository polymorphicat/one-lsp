"""Check same-name TypeScript declarations in the locked VS Code tree.

Both servers must return the exact UTF-16 selectionRange and SymbolKind of
each declaration and its ancestors. A declaration range must enclose its
selection. Its delimiters can differ between parsers.
"""
import argparse
import asyncio
from collections import Counter
from pathlib import Path
import tempfile

from workload import PROJECTS
from accuracy.run import describe
from large import opened
from prepare import verify
from probes import bounds, save
from transport import Server


# Root-to-leaf paths. Each node pins the name, kind and zero-based UTF-16 start.
CASES = {
    "src/vs/base/common/lifecycle.ts": [
        (("DisposableTracker", 5, 54, 13), ("computeLeakingDisposables", 6, 110, 1), ("set", 14, 178, 22)),
        (("SafeDisposable", 5, 612, 13), ("set", 6, 622, 1)),
        (("DisposableMap", 5, 712, 13), ("set", 6, 759, 1)),
    ],
    "src/vs/editor/contrib/find/browser/replacePattern.ts": [
        (("StaticValueReplacePattern", 5, 16, 6), ("staticValue", 7, 18, 29)),
        (("ReplacePiece", 5, 132, 13), ("staticValue", 6, 134, 15)),
        (("ReplacePiece", 5, 132, 13), ("staticValue", 7, 146, 17)),
    ],
    "src/vs/base/browser/touch.ts": [
        (("Gesture", 5, 69, 13), ("ignoreTarget", 6, 113, 15)),
        (("Gesture", 5, 69, 13), ("dispatchEvent", 6, 252, 9), ("ignoreTarget", 14, 270, 14)),
    ],
}


def expected_bindings(text, paths):
    lines = text.split("\n")

    def node(name, kind, line, column):
        token = name.encode("utf-16-le")
        if not lines[line].encode("utf-16-le").startswith(token, 2 * column):
            raise ValueError(f"expected {name} at {line}:{column} in the locked source")
        return name, kind, (line, column), (line, column + len(token) // 2)

    return sorted(tuple(node(*item) for item in path) for path in paths)


def document_bindings(symbols, expected):
    """Keep all matching names and all occupants of the pinned token starts."""
    names = {path[-1][0] for path in expected}
    starts = {path[-1][2] for path in expected}
    found = []
    pending = [(symbols, ())]
    while pending:
        items, parents = pending.pop()
        if not isinstance(items, list):
            raise ValueError("expected a hierarchical document symbol array")
        for item in items:
            name, kind = item["name"], item["kind"]
            start, end = bounds(item["selectionRange"])
            left, right = bounds(item["range"])
            if (not isinstance(name, str) or type(kind) is not int
                    or not left <= start < end <= right):
                raise ValueError("invalid document symbol")
            path = parents + ((name, kind, start, end),)
            if name in names or start in starts:
                found.append(path)
            if "children" in item:
                pending.append((item["children"], path))
    return sorted(found)


async def replay(args, root, side):
    binary = args.one_lsp if side == "one" else None
    project = PROJECTS["ts"]
    command = [str(binary.resolve()), "--stdio"] if binary else project["native"]
    report = {key: project[key] for key in ("repo", "revision", "treeSha256")}
    report.update(side=side, server=describe("ts", binary), positionEncoding="utf-16",
                  nodeFields=["name", "kind", "selectionStart", "selectionEnd"], replies=[])
    with tempfile.TemporaryDirectory(prefix="lsp-outline-") as state:
        server = await Server.launch(command, {"ts": root}, Path(state))
        try:
            init = await server.initialize({"ts": project}, side == "one", args.timeout)
            if init.error is not None:
                raise RuntimeError(f"{side} initialization failed ({init.error})")
            for path, paths in CASES.items():
                text = (root / path).read_text(encoding="utf-8")
                expected = expected_bindings(text, paths)
                doc = {"textDocument": {"uri": (root / path).as_uri()}}
                opened(server, doc, project["language"], text)
                reply = await server.request("textDocument/documentSymbol", doc, args.timeout)
                server.send(method="textDocument/didClose", params=doc)
                actual = []
                error = reply.error
                if error is None:
                    try:
                        actual = document_bindings(reply.result, expected)
                    except (KeyError, TypeError, ValueError):
                        error = "malformed"
                hits = sum((Counter(expected) & Counter(actual)).values())
                report["replies"].append({"path": path, "expected": expected, "actual": actual,
                                          "matches": hits, "extra": len(actual) - hits, "error": error})
                print(side, path, f"{hits}/{len(expected)} exact, {len(actual) - hits} extra",
                      error if error is not None else "", flush=True)
        finally:
            await server.close()
    report["passed"] = all(row["error"] is None and row["actual"] == row["expected"]
                           for row in report["replies"])
    save(args.out / f"document-bindings-{side}.json", report)
    return report["passed"]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--one-lsp", type=Path)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--side", choices=("one", "native", "both"), default="one")
    parser.add_argument("--timeout", type=int, default=120)
    args = parser.parse_args()
    if args.side != "native" and not args.one_lsp:
        parser.error("supply --one-lsp to test One LSP")
    if args.timeout <= 0:
        parser.error("--timeout must be positive")
    root = args.sources.resolve() / "ts"
    verify("ts", root)
    sides = ("one", "native") if args.side == "both" else (args.side,)
    results = [asyncio.run(replay(args, root, side)) for side in sides]
    if not all(results):
        raise SystemExit("Missing, unexpected or malformed TypeScript document symbols")


if __name__ == "__main__":
    main()
