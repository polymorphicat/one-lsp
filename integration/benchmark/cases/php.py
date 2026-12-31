"""Resolve an imported class with native and PHPDoc parameter types."""
from dataclasses import replace

from bench import matches, point


def project(base):
    declaration = base.declaration + r"""
namespace Catalog;
class Book {
    public function title(int $edition): string { return "Edition " . $edition; }
    public function titlePage(): int { return 1; }
    private function titleKey(): string { return "book"; }
}"""
    code = base.code.replace("require_once", "use Catalog\\Book as Volume;\nrequire_once") + r"""
class Series {
    public function title(): int { return 0; }
    public function titleCount(): int { return 10; }
}
function show(Volume $book, Series $series) {
    echo $book->title(1);
    echo $series->title();
}
/** @param Volume $copy */
function preview($copy) {
    echo $copy->title(2);
}"""
    return replace(base, declaration=declaration, code=code)


def inspect(c, case, use, decl, caps):
    uri = use["textDocument"]["uri"]
    target = decl["textDocument"]["uri"]

    def at(token):
        return point(uri, case.code, token)

    method = point(target, case.declaration, "title(")
    typed, doc, other = at("title(1)"), at("title(2)"), at("title()")
    results = {}

    def ask(name, args):
        reply = c.ask("textDocument/" + name, args)
        if c.last_error:
            raise RuntimeError((name, c.last_error["code"]))
        return reply

    alias = ask("definition", at("Volume $book"))
    # Intelephense selects the whole class across lines, one-lsp just its name.
    results["bookName"] = matches(alias, point(target, case.declaration, "Book"))
    results["bookClass"] = matches(alias, point(target, case.declaration, "class Book"))
    for name, pos, expected in (
        ("typed", typed, method), ("doc", doc, method),
        ("series", other, at("title(): int")),
    ):
        hit = ask("definition", pos)
        count = len(hit) if isinstance(hit, list) else int(bool(hit))
        results[name] = {"count": count, "correct": matches(hit, expected)}
    refs = ask("references", {**method, "context": {"includeDeclaration": False}}) or []
    results["refs"] = {"count": len(refs), "typed": matches(refs, typed),
                       "doc": matches(refs, doc), "series": matches(refs, other)}
    hover = ask("hover", at("$copy->"))
    contents = (hover or {}).get("contents")
    text = contents.get("value") if isinstance(contents, dict) else contents
    results["docType"] = r"\Catalog\Book $copy" in str(text) if text else None

    code = case.code.replace("$copy->title(2)", "$copy->tit(2)")
    c.send(method="textDocument/didChange", params={
        "textDocument": {"uri": uri, "version": 2}, "contentChanges": [{"text": code + "\n"}]})
    pos = point(uri, code, "(2)")
    reply = ask("completion", {**pos, "context": {"triggerKind": 1}})
    items = reply.get("items") if isinstance(reply, dict) else reply
    results["completion"] = sorted(it["label"] for it in items or [])
    return results
