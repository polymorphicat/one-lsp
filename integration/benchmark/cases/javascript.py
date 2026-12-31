"""CommonJS destructuring with a JSDoc signature and a local alias."""

from dataclasses import replace

from bench import matches, point
from features import edited, workspace_edits


def project(base):
    declaration = """/** @param {number} n */
exports.scale = function (n) { return n * 2; };

/**
 * @param {number} units
 * @param {string} currency
 * @returns {string}
 */
exports.quote = function (units, currency) { return currency + units; };"""
    code = """// @ts-check
const { scale, quote: formatPrice } = require("./helper");
const options = { formatPrice: false };
const result = formatPrice(scale(7), "$");"""
    return replace(base, declaration=declaration, code=code)


def inspect(c, case, use, decl, caps):
    uri = use["textDocument"]["uri"]
    alias = point(uri, case.code, "formatPrice(")
    target = point(decl["textDocument"]["uri"], case.declaration, "quote")
    found = c.ask("textDocument/definition", alias)
    hover = c.ask("textDocument/hover", alias) or {}
    arg = point(uri, case.code, '"$"')
    hint = c.ask("textDocument/signatureHelp", arg) or {}
    signatures = hint.get("signatures", [])
    active = signatures[hint.get("activeSignature") or 0] if signatures else {}
    ready = c.ask("textDocument/prepareRename", alias) or {}
    span = ready.get("range", ready)
    change = c.ask("textDocument/rename", {**alias, "newName": "renderPrice"}) or {}
    error = c.last_error or {}
    edits = workspace_edits(change)
    expected = case.code.replace("quote: formatPrice", "quote: renderPrice").replace(
        "formatPrice(", "renderPrice(")
    contents = str(hover.get("contents", ""))
    return {
        "aliasToExport": matches(found, target),
        "hoverNames": [name for name in ("quote", "formatPrice") if name in contents],
        "hoverTypedParams": "units: number" in contents and "currency: string" in contents,
        "signature": active.get("label"),
        "activeParameter": active.get("activeParameter", hint.get("activeParameter")),
        "preparedAlias": "start" in span and edited(case.code, [{"range": span, "newText": "x"}])
                         == case.code.replace("formatPrice(", "x("),
        "renameError": error.get("code"),
        "aliasRejected": "alias or qualifier" in error.get("message", ""),
        "renameEdits": sum(map(len, edits.values())),
        "onlyAliasAndCallRenamed": edits.keys() == {uri} and edited(case.code, edits[uri]) == expected,
    }
