"""Trace an imported dataclass through an optional parameter and unsaved edits."""

from dataclasses import replace

from bench import matches, now, point


def project(base):
    return replace(
        base,
        declaration="from dataclasses import dataclass\n\n" + base.declaration + """

@dataclass
class Stock:
    count: int""",
        code="from helper import Stock as Item\n" + base.code + """

def total(item: Item | None) -> int:
    if item is None:
        return 0
    return item.count

order = Item(3)
units = order.count""",
    )


def inspect(c, case, use, decl, caps):
    doc = use["textDocument"]
    uri, helper = doc["uri"], decl["textDocument"]["uri"]

    def query(method, token):
        at = point(uri, case.code, token)
        if method != "signatureHelp":
            at["position"]["character"] += 1
        answer = c.ask("textDocument/" + method, at)
        if c.last_error:
            raise RuntimeError((method, c.last_error["code"]))
        return answer

    def diagnostics(version, body):
        if version > 1:
            c.latest.pop(uri, None)
            c.send(method="textDocument/didChange", params={
                "textDocument": dict(doc, version=version), "contentChanges": [{"text": body + "\n"}]})
        if caps.get("diagnosticProvider") is not None:
            report = c.ask("textDocument/diagnostic", {"textDocument": doc})
            if report.get("version") not in (None, version):
                raise ValueError("stale diagnostic report")
            mode = report.get("oneLsp", {}).get("state", "pull")
            items = report["items"]
        else:
            until = now() + 8
            while uri not in c.latest or c.latest[uri].get("version") not in (version, None):
                c.next(until)
            mode = "push"
            items = c.latest.pop(uri)["diagnostics"]
        errors = []
        for d in items:
            if d.get("severity", 1) == 1:
                start, end = d["range"]["start"], d["range"]["end"]
                token = body.splitlines()[start["line"]][start["character"]:end["character"]]
                errors.append([start["line"] + 1, token, d.get("code")])
        return {"mode": mode, "errors": errors}

    broken = case.code.replace("    if item is None:\n        return 0\n", "")
    broken = broken.replace("Item(3)", 'Item("3")').replace("order.count", "order.cost")
    return {
        "classDefinition": matches(query("definition", "Item(3)"), point(helper, case.declaration, "Stock")),
        "fieldDefinition": matches(query("definition", "count\n"), point(helper, case.declaration, "count")),
        "before": (query("hover", "item is") or {}).get("contents"),
        "after": (query("hover", "item.count") or {}).get("contents"),
        "constructor": [s["label"] for s in (query("signatureHelp", "3)") or {}).get("signatures", [])],
        "diagnostics": [diagnostics(1, case.code), diagnostics(2, broken), diagnostics(3, case.code)],
    }
