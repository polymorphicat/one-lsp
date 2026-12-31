"""C17 macro, prototype and same-spelled fields in different structures."""
from dataclasses import replace

from bench import matches, point
from features import edited, workspace_edits


def project(base):
    header = """#define DOUBLE(x) ((x) * 2)
struct Input { int value; };
struct Output { int value; };
int convert(int n);
"""
    caller = """#include "helper.h"
int convert(int n) { return DOUBLE(n); }
int result(struct Input in, struct Output out) {
    return convert(in.value) + out.value + scale(7);
}"""
    return replace(base, declaration=header + base.declaration, code=caller)


def inspect(c, case, use, decl, caps):
    src, hdr = [p["textDocument"]["uri"] for p in (use, decl)]
    sources = {src: case.code + "\n", hdr: case.declaration + "\n"}

    def at(uri, token):
        return point(uri, sources[uri], token)

    def jump(method, pos, good, other=None):
        result = c.ask("textDocument/" + method, pos)
        if c.last_error:
            return c.last_error["code"]
        return {"target": matches(result, good), "other": bool(other and matches(result, other))}

    def rename(pos, old, new):
        response = c.ask("textDocument/rename", {**pos, "newName": new})
        if c.last_error:
            return c.last_error["code"]
        if not response:
            return "miss"
        changes = workspace_edits(response)
        if changes.keys() - sources.keys():
            return "unexpected file"
        # Compare both whole files, leaving the second structure's field untouched.
        result = {}
        for uri, body in sources.items():
            after = edited(body, changes.get(uri, []))
            expected = body.replace(old, new, 1 if old == "value" else -1)
            result[uri.rsplit("/", 1)[1]] = (
                "hit" if after == expected else "unchanged" if after == body else "unexpected")
        return result

    call, proto, impl = at(src, "convert"), at(hdr, "convert"), at(src, "convert(int")
    field = at(src, "value)")
    first, second = at(hdr, "value; };\nstruct"), at(hdr, "value")
    macro = at(src, "DOUBLE")
    refs = c.ask("textDocument/references", {**call, "context": {"includeDeclaration": True}})
    ref_hits = {name: matches(refs, p) for name, p in
                (("prototype", proto), ("definition", impl), ("call", call))}
    return {
        "functionReferences": c.last_error["code"] if c.last_error else ref_hits,
        "macroDefinition": jump("definition", macro, at(hdr, "DOUBLE")),
        "macroRename": rename(macro, "DOUBLE", "TWICE"),
        "functionDeclaration": jump("declaration", call, proto, impl),
        "functionDefinition": jump("definition", call, impl, proto),
        "functionRename": rename(call, "convert", "transform"),
        "prototypeRename": rename(proto, "convert", "transform"),
        "fieldDefinition": jump("definition", field, first, second),
        "fieldRename": rename(field, "value", "amount"),
    }
