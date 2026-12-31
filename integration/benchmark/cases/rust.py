"""A macro-created receiver, a trait and an unrelated inherent method."""
import time
from dataclasses import replace

from bench import matches, point
from features import edited, workspace_edits


def project(base):
    return replace(base, declaration=base.declaration + """
pub trait Charge { fn fee(&self) -> i32; }
pub struct Meter(pub i32);
impl Charge for Meter { fn fee(&self) -> i32 { self.0 } }
pub struct Coupon;
impl Coupon { pub fn fee(&self) -> i32 { 1 } }""", code="""mod helper;
use helper::{Charge, Meter, Coupon};
macro_rules! meter { ($n:expr) => { Meter($n) }; }
pub fn result() -> i32 {
    let item = meter!(7);
    helper::scale(item.fee() - Coupon.fee())
}""")


def inspect(c, case, use, decl, caps):
    src, dst = use["textDocument"]["uri"], decl["textDocument"]["uri"]
    code, defs = case.code, case.declaration
    # During Cargo reload the first cross-file definition can disappear again.
    deadline, stable = time.monotonic() + 8, 0
    while stable < 3:
        time.sleep(0.2)
        stable = stable + 1 if matches(c.ask("textDocument/definition", use), decl) else 0
        if time.monotonic() > deadline:
            raise TimeoutError("unstable cross-file definition")

    method = point(dst, defs, "fee(&self) -> i32;")
    impl = c.ask("textDocument/implementation", method) or []
    typ = c.ask("textDocument/typeDefinition", point(src, code, "item.fee")) or []
    hierarchy = c.ask("textDocument/prepareTypeHierarchy", point(dst, defs, "Charge {"))

    def expands(namespace):
        macro = c.ask(namespace + "/expandMacro", point(src, code, "meter!")) or {}
        return macro.get("name") == "meter!" and macro.get("expansion", "").strip() == "Meter(7)"

    hints = c.ask("textDocument/inlayHint", {"textDocument": use["textDocument"], "range": {
        "start": {"line": 0, "character": 0}, "end": {"line": len(code.splitlines()), "character": 0}}})

    def item_hint(hint):
        label = hint["label"]
        if isinstance(label, list):
            label = "".join(part["value"] for part in label)
        return hint["position"] == point(src, code, " = meter!")["position"] and label == ": Meter"

    ren = c.ask("textDocument/rename", {**method, "newName": "cost"}) or {}
    edits = workspace_edits(ren)
    exact = (edits.keys() == {src, dst}
             and edited(defs, edits[dst]) == defs.replace("fee", "cost", 2)
             and edited(code, edits[src]) == code.replace("item.fee", "item.cost"))
    return {
        "implementation": len(impl) == 1 and matches(impl, point(dst, defs, "fee(&self) -> i32 { self.0")),
        "typeDefinition": len(typ) == 1 and matches(typ, point(dst, defs, "Meter(pub")),
        "prepareTypeHierarchy": any(t["name"] == "Charge" and t["uri"] == dst for t in hierarchy or []),
        "rust-analyzer/expandMacro": expands("rust-analyzer"),
        "oneLsp/expandMacro": expands("oneLsp"),
        "itemTypeHint": any(item_hint(h) for h in hints or []),
        "traitRename": exact,
    }
