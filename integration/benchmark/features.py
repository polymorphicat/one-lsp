"""Check concrete edit and symbol responses, independently of the timing run."""

import argparse
import json
import time
from pathlib import Path

from bench import CASES, matches, open_case, point, run


def offset(source, pos):
    # All 13 fixture files are ASCII. LSP offsets therefore match characters.
    lines = source.split("\n")
    line, column = pos["line"], pos["character"]
    if not (0 <= line < len(lines) and 0 <= column <= len(lines[line])):
        raise ValueError("invalid position")
    return sum(len(s) + 1 for s in lines[:line]) + column


def edited(source, edits):
    spans = []
    for edit in edits:
        region = edit["range"]
        start, end = [offset(source, region[key]) for key in ("start", "end")]
        spans.append((start, end, edit["newText"]))
    limit = len(source)
    for start, end, text in sorted(spans, reverse=True):
        if not start <= end <= limit:
            raise ValueError("overlapping edits")
        source = source[:start] + text + source[end:]
        limit = start
    return source


def workspace_edits(result, version=1):
    """Collect both LSP WorkspaceEdit shapes and reject stale or duplicate edits."""
    result = result or {}
    changes = dict(result.get("changes") or {})
    for change in result.get("documentChanges") or []:
        document = change.get("textDocument", {})
        uri = document.get("uri")
        if not uri or uri in changes or document.get("version") not in (None, version):
            raise ValueError("unexpected document edit")
        changes[uri] = change["edits"]
    return changes


def rename_result(result, sources, symbol, caller=None, *, version=1):
    if not result:
        return "miss"
    changes = workspace_edits(result, version)
    replacement = symbol + "d"
    if changes.keys() == sources.keys() and all(
        edited(body, changes[uri]) == body.replace(symbol, replacement)
        for uri, body in sources.items()
    ):
        return "hit"
    # TypeScript can rename an imported binding locally, leaving the export intact.
    if caller and changes.keys() == {caller}:
        expected = sources[caller].replace(symbol, replacement)
        expected = expected.replace("{ " + replacement + " }", "{ " + symbol + " as " + replacement + " }")
        if " as " in expected and edited(sources[caller], changes[caller]) == expected:
            return "localAlias"
    return "unexpected"


def probe(c, lang, case, row, deadline):
    use, decl, caps = open_case(c, lang, case, row, deadline, editing=True)
    # A first syntax-only jump can precede a project reload. Check for a
    # stable target again after the same one-second delay on both sides.
    time.sleep(1)
    consecutive = 0
    for _ in range(12):
        if matches(c.ask("textDocument/definition", use, deadline), decl):
            consecutive += 1
            if consecutive == 3:
                break
        else:
            consecutive = 0
        time.sleep(0.2)
    else:
        row["unstable"] = True
    uri = use["textDocument"]["uri"]
    target = decl["textDocument"]["uri"]
    sources = {uri: case.code + "\n", target: case.declaration + "\n"}
    name = case.symbol

    def check(key, provider, method, args, validate):
        if not provider and provider != {}:
            row[key] = "unadvertised"
            return
        try:
            result = c.ask(method, args, deadline)
            if c.last_error:
                row[key] = "error:" + str(c.last_error["code"])
                return
            success = validate(result)
            row[key] = success if isinstance(success, str) else ("hit" if success else "miss")
        except (KeyError, ValueError, TypeError, TimeoutError) as exc:
            row[key] = type(exc).__name__

    rename = caps.get("renameProvider")
    check("prepare", isinstance(rename, dict) and rename.get("prepareProvider"),
          "textDocument/prepareRename", use,
          lambda r: r and (r.get("defaultBehavior") or edited(sources[uri], [
              {"range": r.get("range", r), "newText": "X"}]) == "X".join(sources[uri].rsplit(name, 1))))
    check("renameUse", rename, "textDocument/rename", {**use, "newName": name + "d"},
          lambda result: rename_result(result, sources, name, uri))
    check("renameDeclaration", rename, "textDocument/rename", {**decl, "newName": name + "d"},
          lambda result: rename_result(result, sources, name))
    check("search", caps.get("workspaceSymbolProvider"), "workspace/symbol", {"query": name},
          lambda result: any(name in item["name"] and matches(item["location"], decl)
                             for item in result or [] if "range" in item.get("location", {})))

    def change(version, text):
        c.send(method="textDocument/didChange", params={
            "textDocument": {"uri": uri, "version": version}, "contentChanges": [{"text": text}]})

    prefix = name[:3]
    code = prefix.join(sources[uri].rsplit(name, 1))
    change(2, code)
    where = point(uri, code, prefix)
    where["position"]["character"] += len(prefix)

    def suggests(result):
        items = result.get("items") if isinstance(result, dict) else result
        return any(item.get("filterText") == name or item["label"].split("(")[0].strip() == name
                   for item in items or [])

    check("completion", caps.get("completionProvider"), "textDocument/completion",
          {**where, "context": {"triggerKind": 1}}, suggests)
    space, clean = ("    7", " 7") if lang == "shellscript" else ("(  7  )", "(7)")
    code = sources[uri].replace(clean, space)
    change(3, code)
    check("format", caps.get("documentFormattingProvider"), "textDocument/formatting",
          {"textDocument": {"uri": uri}, "options": {"tabSize": 4, "insertSpaces": True}},
          lambda result: result and name + clean in edited(code, result))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--one", type=Path, required=True)
    parser.add_argument("--native", type=Path, default=Path(__file__).with_name("native.json"))
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--rounds", type=int, default=1)
    parser.add_argument("--languages", nargs="+", default=list(CASES), choices=CASES)
    parser.add_argument("--sides", nargs="+", default=["one", "native"], choices=["one", "native"])
    args = parser.parse_args()
    commands = json.loads(args.native.read_text())
    args.out.mkdir(parents=True, exist_ok=True)
    with (args.out / "features.jsonl").open("x") as out:
        for trial in range(1, args.rounds + 1):
            for lang in args.languages:
                for side in args.sides:
                    cmd = commands[lang] if side == "native" else [str(args.one.resolve())]
                    row = run(lang, side, cmd, trial, args.out, 60, probe)
                    keys = ("language", "side", "trial", "definitionMiss", "unstable", "prepare",
                            "renameUse", "renameDeclaration", "search", "completion", "format", "failure")
                    record = {k: row[k] for k in keys if k in row}
                    print(json.dumps(record), file=out, flush=True)
                    print(record, flush=True)
