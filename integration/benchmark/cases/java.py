"""Distinguish a Java interface implementation and a same-arity overload."""
from dataclasses import replace

from bench import matches, point
from features import edited, workspace_edits


def project(base):
    return replace(base, declaration="""package demo;
public class Helper implements Renderer {
    public String render(int value) { return String.valueOf(value); }
    public String render(String text) { return text.trim(); }
    public static int scale(int n) { return n * 2; }
}""", code="""package demo;
interface Renderer {
    String render(int number);
}
public class Caller {
    public String result(Helper helper) {
        return helper.render(3) + helper.render("x") + Helper.scale(7);
    }
}""")


def inspect(c, case, use, decl, caps):
    src, dst = use["textDocument"]["uri"], decl["textDocument"]["uri"]
    sites = {
        "contract": point(src, case.code, "render(int number"),
        "intCall": point(src, case.code, "render(3)"),
        "stringCall": point(src, case.code, 'render("x")'),
        "int": point(dst, case.declaration, "render(int value"),
        "string": point(dst, case.declaration, "render(String text"),
    }

    def locations(method, site, **params):
        result = c.ask("textDocument/" + method, {**sites[site], **params}, 35)
        if result is None:
            return None
        items = result if isinstance(result, list) else [result]
        return sorted(next((key for key, pos in sites.items() if matches(item, pos)), "other")
                      for item in items)

    def rename_string():
        result = c.ask("textDocument/rename", {**sites["stringCall"], "newName": "clean"})
        if not result:
            return "noEdit"
        changes = workspace_edits(result)
        files = {src: case.code + "\n", dst: case.declaration + "\n"}
        expected = {src: files[src].replace('render("x")', 'clean("x")'),
                    dst: files[dst].replace("render(String", "clean(String")}
        if changes.keys() == files.keys() and all(
                edited(text, changes[uri]) == expected[uri] for uri, text in files.items()):
            return "stringOnly"
        return "unexpected"

    return {
        "implementation": locations("implementation", "contract"),
        "intDefinition": locations("definition", "intCall"),
        "stringDefinition": locations("definition", "stringCall"),
        "stringReferences": locations("references", "string", context={"includeDeclaration": False}),
        "renameString": rename_string(),
    }
