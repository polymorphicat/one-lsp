"""Resolve Kotlin extension overloads through a nullable receiver."""
from dataclasses import replace

from bench import matches, now, point
from features import edited, workspace_edits


def project(base):
    return replace(base, declaration=base.declaration + """
class User(val cardName: String)
class Team(val cardSize: Int)
fun User.cardLabel(): String = cardName
fun Team.cardLabel(): Int = cardSize
fun Team.cardCount(): Int = cardSize""", code=base.code + """
fun userLabel(user: User?): String? = user?.cardLabel()
fun teamLabel(team: Team): Int = team.cardLabel()""")


def inspect(c, case, use, decl, caps):
    uri, target = use["textDocument"]["uri"], decl["textDocument"]["uri"]
    sources = {uri: case.code + "\n", target: case.declaration + "\n"}

    def after(file, prefix):
        p = point(file, sources[file], prefix + "cardLabel")
        p["position"]["character"] += len(prefix)
        return p

    calls = {"User": after(uri, "user?."), "Team": after(uri, "team.")}
    defs = {name: after(target, "fun " + name + ".") for name in ("User", "Team")}
    result = {}
    for name, call in calls.items():
        reply = c.ask("textDocument/definition", call)
        result["definition" + name] = [key for key, p in defs.items() if matches(reply, p)]

        refs = c.ask("textDocument/references", {**defs[name], "context": {"includeDeclaration": False}})
        result["references" + name] = [key for key, p in calls.items() if matches(refs, p)]
        hover = c.ask("textDocument/hover", call)
        signature = f"fun {name}.cardLabel(): " + ("String" if name == "User" else "Int")
        result["hover" + name] = signature in str((hover or {}).get("contents"))

    rename = c.ask("textDocument/rename", {**calls["User"], "newName": "displayName"})
    changes = workspace_edits(rename)
    for file, tag in ((uri, "Caller"), (target, "Helper")):
        body = sources[file]
        updated = edited(body, changes.get(file, []))
        expected = body.replace("cardLabel", "displayName", 1)
        result["rename" + tag] = ("User" if updated == expected else
                                  "unchanged" if updated == body else "unexpected")
    result["renameEditCount"] = sum(len(edits) for edits in changes.values())

    def change(version, body):
        c.send(method="textDocument/didChange", params={
            "textDocument": {"uri": uri, "version": version}, "contentChanges": [{"text": body}]})

    change(2, sources[uri].replace("user?.cardLabel()", "user?.card"))
    where = after(uri, "user?.")
    where["position"]["character"] += len("card")
    reply = c.ask("textDocument/completion", {**where, "context": {"triggerKind": 1}})
    items = reply.get("items") if isinstance(reply, dict) else reply
    names = {i["label"].split("(")[0].strip() for i in items or []}
    result["userCompletion"] = sorted(names & {"cardName", "cardLabel", "cardSize", "cardCount"})
    c.latest.pop(uri, None)
    change(3, sources[uri].replace("user?.", "user."))
    line = calls["User"]["position"]["line"]

    def codes(items):
        return [d.get("code") for d in items if d["range"]["start"]["line"] == line]

    if caps.get("diagnosticProvider") is not None:
        reply = c.ask("textDocument/diagnostic", {"textDocument": {"uri": uri}})
        result["unsafeCall"] = codes(reply["items"]) if reply and "items" in reply else None
    else:
        deadline = now() + 6
        result["unsafeCall"] = "timeout"
        while now() < deadline:
            try:
                c.next(deadline)
            except TimeoutError:
                break
            event = c.latest.pop(uri, {})
            if event.get("version") in (None, 3) and "UNSAFE_CALL" in codes(event.get("diagnostics", [])):
                result["unsafeCall"] = codes(event["diagnostics"])
                break
    return result
