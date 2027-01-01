"""Extra navigation contracts frozen separately from the original 109 requests."""

from .cases import fixture, definition, decl, implementation, refs, typed

# A package and its exported value have distinct identities. A pointer method
# counts for implementations, while a method of a different signature does not.
GO_RECEIVERS = fixture(["go"], {
    "go.mod": "module example.org/actions\n\ngo 1.24.0",
    "labels/labels.go": """package labels

var «export»Caption = "label"
""",
    "api.go": """package actions

type «type»Emitter interface { «api»Emit(int) }
type «real»Speaker struct{}
func (*Speaker) «run»Emit(n int) {}
type Silent struct{}
func (Silent) Emit(n string) {}
var Caption = "unrelated"
""",
    "caller.go": """package actions

import «alias»ids "example.org/actions/labels"

func label(«arg»item string) string {
    if item != "" {
        «local»item := «module»ids.«value»Caption
        return «inner»item
    }
    return «outer»item
}
func send(out Emitter) { out.«call»Emit(1) }
""",
}, [
    definition("module", "alias", label="alias token"),
    definition("value", "export", label="imported variable"),
    definition("inner", "local", label="inner binding shadows parameter"),
    definition("outer", "arg", label="outer binding after nested block"),
    refs("local", "inner"),
    definition("call", "api", label="interface member"),
    implementation("call", "run", label="single pointer implementation"),
    implementation("type", "real", label="one implementing type"),
])

# Access rather than invocation avoids canonical overload selection for a
# call. The discriminator in the last function rules out the other member.
TS_PROPERTIES = fixture(["typescript"], {
    "tsconfig.json": '{"compilerOptions":{"strict":true,"target":"ES2022","module":"commonjs"}}',
    "models.ts": """interface Shared { «shared»currency: string }
export interface A extends Shared { kind: "a"; «a»price: number }
export interface B extends Shared { kind: "b"; «b»price: number }
export interface Unrelated { kind: "c"; price: number }
export class «class»Invoice { «ctor»constructor(public id: number) {} }
export function «str»size(x: string): number
export function «num»size(x: number): number
export function «body»size(x: string | number) { return Number(x) }
""",
    "caller.ts": """import { A, B, Invoice, size } from "./models"
export function cost(v: A | B) { return /* 🧭 */ v.«both»price }
export function unit(v: A | B) { return v.«unit»currency }
export function selected(v: A | B) {
    if (v.kind === "a") return v.«onlyA»price
    return v.«onlyB»price
}
export const invoice = new «new»Invoice(1)
export const total = «text»size("2") + «number»size(3)
""",
}, [
    definition("both", "a", "b", label="union property without invocation"),
    definition("unit", "shared", label="shared inherited member"),
    definition("onlyA", "a", label="discriminator inside branch"),
    definition("onlyB", "b", label="remaining branch after return"),
    definition("new", "class", "ctor", label="class and explicit constructor"),
    definition("text", "str", label="string overload"),
    definition("number", "num", label="number overload"),
    implementation("number", "body", label="one common overload implementation"),
])

PY_INHERITANCE = fixture(["python"], {
    "models.py": """class «base»Base:
    def «describe»describe(self): return "shape"
class «left»Circle(Base):
    def «c»area(self): return 1
class «right»Box(Base):
    def «b»area(self): return 4
class Noise:
    def area(self): return 12
""",
    "caller.py": """from typing import Union as Either
from models import Box, Circle, Base
def area(v: Either[Circle, Box]):
    return «value»v.«both»area()
def label(v: Circle | Box):
    return v.«shared»describe()
def known(v: Circle | Box):
    if isinstance(v, Circle):
        return v.«single»area()
    return None
""",
}, [
    definition("both", "c", "b", label="typing.Union via an alias"),
    typed("value", "left", "right"),
    definition("shared", "describe", label="same base declaration via two arms"),
    definition("single", "c", label="isinstance guard"),
    implementation("base", "left", "right", label="inherited type"),
])

RUST_TRAIT = fixture(["rust"], {
    "Cargo.toml": '[package]\nname="draw"\nversion="0.1.0"\nedition="2021"',
    "src/palette.rs": """pub trait Brush { fn «proto»paint(&self); }
pub struct Red;
impl Brush for Red { fn «body»paint(&self) {} }
pub struct Wrong;
impl Wrong { pub fn paint(&self) {} }
""",
    "src/lib.rs": """mod palette;
use palette::{Brush, Red};
pub fn concrete(brush: Red) { brush.«call»paint(); }
pub fn dynamic(brush: &dyn Brush) { brush.«dynamic»paint(); }
""",
}, [
    definition("call", "body", label="concrete implementation"),
    decl("call", "proto"),
    definition("dynamic", "proto", label="trait object"),
    implementation("dynamic", "body", label="single implementation of the trait method"),
])

ADDITIONAL = {
    "go-receivers": GO_RECEIVERS,
    "typescript-properties": TS_PROPERTIES,
    "python-inheritance": PY_INHERITANCE,
    "rust-trait": RUST_TRAIT,
}
