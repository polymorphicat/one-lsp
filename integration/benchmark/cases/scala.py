"""Inspect pattern variables and extension methods after unpacking Box[T]."""
from dataclasses import replace

from bench import matches, point
from features import edited, workspace_edits


def project(base):
    return replace(base, declaration=base.declaration + """
case class Box[T](value: T)
case class Product(labelText: String)
case class Batch(labelCount: Int)
object Labels {
  extension (p: Product) def labelUpper: String = p.labelText.toUpperCase
  extension (b: Batch) def labelTotal: String = b.labelCount.toString
}""", code=base.code + """
import Labels.*
object Printer {
  def show(box: Box[Product]): String = box match {
    case Box(item) => item.labelUpper
  }
  def count(box: Box[Batch]): String = box match {
    case Box(item) => item.labelTotal
  }
}""")


def inspect(c, case, use, decl, caps):
    uri, target = use["textDocument"]["uri"], decl["textDocument"]["uri"]
    body = case.code + "\n"
    methods = {"Product": "labelUpper", "Batch": "labelTotal"}
    defs = {k: point(target, case.declaration, name) for k, name in methods.items()}
    binders = {k: point(uri, body, "item) => item." + name) for k, name in methods.items()}
    calls = {k: point(uri, body, "item." + name) for k, name in methods.items()}
    result = {}
    for key, name in methods.items():
        hover = c.ask("textDocument/hover", calls[key])
        result[key] = {"hover": (hover or {}).get("contents")}
        binding = c.ask("textDocument/definition", calls[key])
        extension = c.ask("textDocument/definition", point(uri, body, name))
        result[key]["binding"] = [k for k, p in binders.items() if matches(binding, p)]
        result[key]["extension"] = [k for k, p in defs.items() if matches(extension, p)]

    rename = c.ask("textDocument/rename", {**calls["Product"], "newName": "product"})
    changes = workspace_edits(rename)
    result["renameEdits"] = sum(len(edits) for edits in changes.values())
    result["renameProductOnly"] = (
        changes.keys() == {uri} and edited(body, changes[uri]) == body.replace("item", "product", 2)
    )

    for version, (key, name) in enumerate(methods.items(), 2):
        partial = body.replace(name, "label")
        c.send(method="textDocument/didChange", params={
            "textDocument": {"uri": uri, "version": version}, "contentChanges": [{"text": partial}]})
        where = point(uri, partial, "item.label\n")
        where["position"]["character"] += len("item.label")
        reply = c.ask("textDocument/completion", {**where, "context": {"triggerKind": 1}})
        items = reply.get("items") if isinstance(reply, dict) else reply
        result[key]["completion"] = [i["label"] for i in items or [] if "label" in i["label"]]
    return result
