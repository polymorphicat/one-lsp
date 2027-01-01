"""Exercise reference cache invalidation on unsaved callers in the VS Code tree."""
import argparse
from hashlib import sha256
import json
from pathlib import Path

from workload import BENCH, position
from accuracy.run import describe, validate
from accuracy.verification import exact
from large import changed
from probes import point, range_digest, session


def renamed(text, query):
    """Change exactly one token. Keep every subsequent UTF-16 position stable."""
    lines = text.split("\n")
    line = lines[query["line"]]
    off = len(line.encode("utf-16-le")[:query["character"] * 2].decode("utf-16-le"))
    word = query["symbol"]
    if not word.isascii() or not word or not line.startswith(word, off):
        raise ValueError("expected an ASCII name at the pinned call site")
    replacement = "Q" + sha256(word.encode()).hexdigest()[:len(word)-1]
    if replacement in text or len(replacement) != len(word):
        raise ValueError("cannot produce an unused spelling of the same width")
    lines[query["line"]] = line[:off] + replacement + line[off+len(word):]
    return "\n".join(lines)


def check_change(query, original, edited):
    call = position(query)
    kept = [entry for entry in original if entry[:3] != call]
    if len(kept) != len(original) - 1 or edited != kept:
        raise ValueError("expected only the edited occurrence to disappear")


def exercise(client, query, timeout):
    use = point(client.root, query)
    decl = point(client.root, query["definition"])
    text = (client.root / query["path"]).read_text(encoding="utf-8")
    edited = renamed(text, query)

    def inspect(target):
        if not exact(client.request("definition", use, timeout), target):
            raise ValueError("unexpected definition after opening or editing a caller")
        matches = []
        for _ in range(2):
            reply = client.request("references", decl, timeout, include_ranges=True)
            if any(reply.get(key) for key in ("error", "external", "duplicates", "malformed")):
                raise ValueError("invalid reference reply")
            matches.append(reply["ranges"])
        if matches[0] != matches[1]:
            raise ValueError("reference ranges changed on repeat")
        return matches[0]

    client.open(use)
    client.open(decl)
    original = inspect(query["definition"])
    changed(client, use, 2, edited)
    removed = inspect(None)
    check_change(query, original, removed)
    changed(client, use, 3, text)
    if inspect(query["definition"]) != original:
        raise ValueError("reference ranges changed after restoring the original text")
    client.release(decl)
    client.release(use)
    return {"count": len(original), "original": range_digest(original), "edited": range_digest(removed)}


def check_order(args, root, queries):
    """Does a preceding caller scan change subsequent results in the same open files?"""
    slot = 69
    if queries[slot]["symbol"] != "dispose":
        raise ValueError("the pinned high-fanout query moved")
    answers = []
    for name in ("first", "after-scan"):
        with session(root, "ts", args.out / "logs" / name, args.one_lsp) as client:
            for query in queries[:slot+1]:
                client.open(point(root, query))
            if name == "after-scan":
                prior = client.request("references", point(root, queries[0]), args.timeout)
                if not prior.get("locations"):
                    raise ValueError("failed to prime script word hints")
            use = point(root, queries[slot])
            if not exact(client.request("definition", use, args.timeout), queries[slot]["definition"]):
                raise ValueError("unexpected dispose declaration")
            reply = client.request("references", use, args.timeout, include_ranges=True)
            if (not reply.get("ranges") or position(queries[slot]) not in reply["locations"]
                    or any(reply.get(k) for k in ("error", "external", "duplicates", "malformed"))):
                raise ValueError("invalid dispose reference result")
            answers.append(reply["ranges"])
    if answers[0] != answers[1]:
        raise ValueError("an unrelated earlier scan changed the dispose reference ranges")
    return {"index": slot, "count": len(answers[0]), "rangesSha256": range_digest(answers[0])}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sources", type=Path, required=True)
    parser.add_argument("--one-lsp", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--timeout", type=int, default=140)
    parser.add_argument("--check-order", action="store_true",
                        help="also compare cold and primed caller scans at a common method")
    args = parser.parse_args()
    root = (args.sources / "ts").resolve()
    raw = (BENCH / "accuracy/plans/ts.json").read_bytes()
    plan = json.loads(raw)
    result = {"planSha256": sha256(raw).hexdigest(), "sourceSha256": validate(root, "ts", plan),
              "server": describe("ts", args.one_lsp), "replies": {}}
    # A direct import, member calls, a high-fanout helper and a common method.
    for mode in ("onDemand", "preload"):
        answers = result["replies"][mode] = {}
        with session(root, "ts", args.out / "logs" / mode, args.one_lsp, mode=mode) as client:
            for index in (8, 7, 3, 0):
                q = plan["queries"][index]
                answers[index] = exercise(client, q, args.timeout)
                print(mode, q["symbol"], answers[index]["count"], "edit and restore passed", flush=True)
    if args.check_order:
        result["order"] = check_order(args, root, plan["queries"])
        print("dispose, first and after another search", result["order"]["count"], flush=True)
    (args.out / "references.json").write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
