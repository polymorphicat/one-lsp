"""Trace a sourced variable shadowed by a function-local binding."""

from dataclasses import replace

from bench import matches, now, point
from features import edited, workspace_edits


def project(base):
    return replace(
        base,
        declaration='#!/bin/bash\ntarget_dir="$1"\n' + base.declaration,
        code=base.code + """
report() {
    local target_dir="$1"
    echo "$target_dir"
}
report tmp
echo $target_dir""",
    )


def inspect(c, case, use, decl, caps):
    caller, helper = (p["textDocument"]["uri"] for p in (use, decl))
    files = {caller: case.code + "\n", helper: case.declaration + "\n"}
    name, new = "target_dir", "output_dir"
    locations = {
        "global": point(helper, case.declaration, name),
        "local": point(caller, case.code, name + "="),
        "inside": point(caller, case.code, name + '"'),
        "outside": point(caller, case.code, name),
    }

    def ask(method, at, **extra):
        reply = c.ask("textDocument/" + method, {**at, **extra})
        if c.last_error:
            raise RuntimeError((method, c.last_error["code"]))
        return reply

    def targets(items):
        if isinstance(items, dict):
            items = [items]
        return sorted(next((k for k, p in locations.items() if matches(item, p)), "other")
                      for item in items or [])

    source = ask("definition", point(caller, case.code, case.target))
    results = {"source": matches(source, point(helper, case.declaration, "#!"))}
    for scope in ("inside", "outside"):
        pos = locations[scope]["position"]
        at = dict(locations[scope], position=dict(pos, character=pos["character"] + 1))
        definitions = ask("definition", at)
        refs = ask("references", at, context={"includeDeclaration": True})
        rename = ask("rename", at, newName=new) or {}
        edits = workspace_edits(rename)
        if scope == "inside":
            expected = {caller: files[caller].replace(name, new, 2)}
        else:
            expected = {helper: files[helper].replace(name, new), caller: new.join(files[caller].rsplit(name, 1))}
        correct = edits.keys() == expected.keys() and all(
            edited(files[u], edits[u]) == expected[u] for u in edits)
        results[scope] = {"definitions": targets(definitions), "refs": targets(refs), "rename": correct}

    doc = use["textDocument"]
    for version, key in [(1, "unquoted"), (2, "quoted")]:
        if version == 2:
            fixed = files[caller].replace("echo $target_dir", 'echo "$target_dir"')
            c.send(method="textDocument/didChange", params={
                "textDocument": dict(doc, version=version), "contentChanges": [{"text": fixed}]})
        if caps.get("diagnosticProvider") is not None:
            report = ask("diagnostic", {"textDocument": doc})
            if report.get("version") not in (None, version):
                raise ValueError("stale diagnostic report")
            results["mode"] = report.get("oneLsp", {}).get("state", "pull")
            items = report["items"]
        else:
            until = now() + 5
            while caller not in c.latest or c.latest[caller].get("version") not in (None, version):
                c.next(until)
            results["mode"] = "push"
            items = c.latest.pop(caller)["diagnostics"]
        results[key] = [[d.get("code"), d["range"]["start"]["line"] + 1] for d in items]
    return results
