"""Check whether narrowing resolves two properties with identical spellings."""

from dataclasses import replace

from bench import matches, point
from features import edited, workspace_edits


def project(base):
    return replace(
        base,
        declaration=base.declaration + """
export type Result<T> =
  | { kind: "ok"; value: T }
  | { kind: "error"; value: string };""",
        code='import type { Result } from "./helper";\n' + base.code + """
export function display(r: Result<number>) {
  if (r.kind === "ok") return r.value.toFixed(2);
  return r.value.toUpperCase();
}""",
    )


def inspect(c, case, use, decl, caps):
    caller, helper = (p["textDocument"]["uri"] for p in (use, decl))
    sources = {caller: case.code + "\n", helper: case.declaration + "\n"}
    fields = {"ok": "value: T", "error": "value: string"}
    methods = {"ok": "toFixed", "error": "toUpperCase"}

    def rename(at):
        reply = c.ask("textDocument/rename", {**at, "newName": "payload"})
        if c.last_error:
            message = c.last_error["message"].split(":")[0]
            return {"code": c.last_error["code"], "reason": message if "/" not in message else None}
        if not reply:
            return "miss"
        edits = workspace_edits(reply)
        if edits.keys() != sources.keys():
            return "unexpectedFiles"
        actual = {uri: edited(body, edits[uri]) for uri, body in sources.items()}
        for branches in (["ok"], ["error"], ["ok", "error"]):
            expected = sources.copy()
            for name in branches:
                field, member = fields[name], "value." + methods[name]
                expected[helper] = expected[helper].replace(field, field.replace("value", "payload"))
                expected[caller] = expected[caller].replace(member, member.replace("value", "payload"))
            if actual == expected:
                return branches
        return "unexpectedEdits"

    results = {}
    for branch, method in methods.items():
        at = point(caller, case.code, "value." + method)
        at["position"]["character"] += 1  # Inside the property, off the preceding dot.
        definitions = c.ask("textDocument/definition", at) or []
        hover = c.ask("textDocument/hover", at) or {}
        member = point(caller, case.code, method)
        reply = c.ask("textDocument/completion", {**member, "context": {"triggerKind": 1}})
        items = reply.get("items") if isinstance(reply, dict) else reply
        labels = {item["label"] for item in items or []}
        results[branch] = {
            "hover": hover.get("contents"),
            "definitionCount": len(definitions) if isinstance(definitions, list) else 1,
            "targets": [name for name, token in fields.items()
                        if matches(definitions, point(helper, case.declaration, token))],
            "methods": [m for m in methods.values() if m in labels],
            "rename": rename(at),
        }
    return results
