"""C++17 template argument deduction and overload selection."""
from dataclasses import replace

from bench import matches, point
from features import edited, workspace_edits


def project(base):
    return replace(base, declaration=base.declaration + """
template<class T> struct Box { T value; };
template<class T> T unpack(Box<T> box) { return box.value; }
inline int pixels(int units) { return units; }
inline int pixels(double inches) { return int(96 * inches); }
#define WIDTH(x) pixels(x)
struct Shape { virtual int width() const = 0; };
struct Icon : Shape { int width() const override { return 16; } };
struct Label { int width() const { return 12; } };""", code="""#include "helper.hpp"
int result(const Shape& shape) {
    auto units = unpack(Box<int>{scale(7)});
    auto inches = unpack(Box<double>{1.5});
    return pixels(units) + pixels(inches) + WIDTH(2) + shape.width();
}""")


def inspect(c, case, use, decl, caps):
    src, dst = use["textDocument"]["uri"], decl["textDocument"]["uri"]
    targets = {"int": "pixels(int", "double": "pixels(double", "macro": "WIDTH(x)",
               "Shape": "width() const = 0", "Icon": "width() const override", "Label": "width() const {"}
    sites = {key: point(dst, case.declaration, token) for key, token in targets.items()}
    for key, token in {"units": "pixels(units)", "inches": "pixels(inches)", "expanded": "WIDTH(2)"}.items():
        sites[key] = point(src, case.code, token)

    def hover(token):
        result = c.ask("textDocument/hover", point(src, case.code, token))
        if c.last_error:
            return c.last_error["code"]
        if not result:
            return None
        body = result["contents"]
        text = body["value"] if isinstance(body, dict) else body
        return [s for s in text.splitlines() if ("unpack" in s and "(" in s) or s == "pixels(2)"]

    def locations(method, pos, **kwargs):
        result = c.ask("textDocument/" + method, {**pos, **kwargs})
        if c.last_error:
            return c.last_error["code"]
        if result is None:
            return None
        items = result if isinstance(result, list) else [result]
        return sorted(next((key for key, site in sites.items() if matches(item, site)), "other")
                      for item in items)

    def rename():
        result = c.ask("textDocument/rename", {**sites["inches"], "newName": "fromInches"})
        if c.last_error:
            return c.last_error["code"]
        if not result:
            return "noEdit"
        changes = workspace_edits(result)
        sources = {src: case.code + "\n", dst: case.declaration + "\n"}
        expected = {src: sources[src].replace("pixels(inches)", "fromInches(inches)"),
                    dst: sources[dst].replace("pixels(double", "fromInches(double")}
        correct = changes.keys() == sources.keys() and all(
            edited(text, changes[uri]) == expected[uri] for uri, text in sources.items())
        return "doubleOnly" if correct else "unexpected"

    return {"intHover": hover("unpack(Box<int>"), "doubleHover": hover("unpack(Box<double>"),
            "macroHover": hover("WIDTH(2)"), "macroDefinition": locations("definition", sites["expanded"]),
            "unitsDefinition": locations("definition", sites["units"]),
            "inchesDefinition": locations("definition", sites["inches"]),
            "intReferences": locations("references", sites["int"], context={"includeDeclaration": False}),
            "doubleReferences": locations("references", sites["double"], context={"includeDeclaration": False}),
            "virtualDefinition": locations("definition", point(src, case.code, "width()")),
            "virtualImplementation": locations("implementation", sites["Shape"]), "rename": rename()}
