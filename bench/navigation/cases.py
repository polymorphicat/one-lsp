"""Pinned, handwritten targets. A marker identifies a UTF-16 token start, not a line."""
from dataclasses import dataclass
from pathlib import PurePosixPath
import re


@dataclass(frozen=True)
class Query:
    method: str
    at: str
    targets: tuple[str, ...]
    label: str


def definition(at, *targets, label="static binding"):
    return Query("definition", at, targets, label)


def implementation(at, *targets, label="interface dispatch"):
    return Query("implementation", at, targets, label)


def decl(at, *targets):
    return Query("declaration", at, targets, "declared name")


def typed(at, *targets):
    return Query("typeDefinition", at, targets, "static type")


def refs(at, *targets):
    return Query("references", at, targets, "uses without the declaration")


MARKER = re.compile(r"«(\w+)»")
Point = tuple[str, int, int]


@dataclass
class Fixture:
    languages: tuple[str, ...]
    files: dict[str, str]
    tokens: dict[str, Point]
    queries: tuple[Query, ...]

    def expected(self, query):
        return {self.tokens[name] for name in query.targets}


def fixture(languages, sources, queries):
    tokens = {}
    files = {}
    for name, marked in sources.items():
        if PurePosixPath(name).is_absolute() or ".." in PurePosixPath(name).parts:
            raise ValueError(f"invalid fixture file {name}")
        lines = []
        for i, line in enumerate(marked.splitlines()):
            last, text = 0, ""
            for m in MARKER.finditer(line):
                key = m[1]
                if key in tokens or not line[m.end():].strip():
                    raise ValueError(f"invalid marker {key}")
                text += line[last:m.start()]
                tokens[key] = (name, i, len(text.encode("utf-16-le")) // 2)
                last = m.end()
            lines.append(text + line[last:])
        files[name] = "\n".join(lines) + "\n"
        if "«" in files[name] or "»" in files[name]:
            raise ValueError("unparsed marker")
    result = Fixture(tuple(languages), files, tokens, tuple(queries))
    keys = set()
    for q in queries:
        if q.at not in tokens or (q.at, q.method) in keys:
            raise ValueError(f"missing or duplicate request {q}")
        keys.add((q.at, q.method))
        if len(result.expected(q)) != len(q.targets):
            raise ValueError(f"duplicate destination {q}")
    return result


# Asking for the definition and asking for implementations at *the same*
# reference must not silently change the expected set of either request.
def dispatch(*, types=True, unused=True):
    cases = [
        definition("use", "param", label="parameter"),
        decl("use", "param"),
        typed("use", "contract"),
        refs("param", "use", "use2"),
        definition("call", "prototype", label="interface method"),
        decl("call", "prototype"),
        implementation("call", "redMethod", "blueMethod"),
        implementation("prototype", "redMethod", "blueMethod"),
        definition("concrete", "redMethod", label="concrete method"),
        definition("localUse", "local", label="local variable"),
    ]
    if types:
        cases.append(implementation("contract", "red", "blue", label="implementing types"))
    if unused:
        cases.append(implementation("unused", label="no implementation"))
    return cases


GO = fixture(["go"], {
    "go.mod": "module example.org/draw\n\ngo 1.24.0",
    "shade/shade.go": """package shade

func «imported»Ink() int { return 4 }""",
    "palette.go": """package draw

type «contract»Painter interface {
    «prototype»Draw(int) int
    Ready() bool
}
type «unused»Eraser interface { Erase() }

type «red»Red struct{}
func (Red) «redMethod»Draw(n int) int { return n }
func (Red) Ready() bool { return true }
type «blue»Blue struct{}
func (*Blue) «blueMethod»Draw(n int) int { return n+1 }
func (*Blue) Ready() bool { return false }

// Neither the right spelling alone nor a partial method set is sufficient.
type Wrong struct{}
func (Wrong) Draw(n string) int { return 3 }
func (Wrong) Ready() bool { return true }
type Partial struct{}
func (Partial) Draw(n int) int { return n }
func Ink() int { return 9 }
""",
    "caller.go": """package draw

import «alias»paint "example.org/draw/shade"

func count(«param»p Painter) int {
    «local»t := «use»p.«call»Draw(1)
    return «localUse»t + «use2»p.Draw(«aliasUse»paint.«ink»Ink())
}
func once(v Red) int { return v.«concrete»Draw(1) }""",
}, dispatch() + [
    definition("ink", "imported", label="qualified import"),
    definition("aliasUse", "alias", label="explicit import alias"),
])


TS = fixture(["typescript"], {
    "tsconfig.json": '{"compilerOptions":{"strict":true,"target":"ES2022","module":"commonjs"}}',
    "palette.ts": """export interface «contract»Painter { «prototype»draw(n: number): number }
export interface «unused»Eraser { erase(): void }
export class «red»Red implements Painter {
    «redMethod»draw(n: number) { return n }
}
export class «blue»Blue implements Painter {
    «blueMethod»draw(n: number) { return n+1 }
}
export class Wrong { draw(n: string) { return n } }
export function «imported»ink() { return 2 }
export interface Low { «left»cost(): number }
export interface High { «right»cost(): number }
export interface Unrelated { cost(n: string): string }
export interface «mergeA»Swatch { code: string }
export interface «mergeB»Swatch { rgb: number }
""",
    "noise.ts": """export function ink() { return 9 }
export class Red { draw(n: string) { return n } }""",
    "caller.ts": """import { Painter, Red, Low, High, Swatch, «import»ink } from "./palette"
export function count(«param»p: Painter) {
    const «local»t = «use»p.«call»draw(1)
    return «localUse»t + «use2»p.draw(«ink»ink())
}
export function once(v: Red) { return v.«concrete»draw(1) }
export function fee(value: Low | High) { return value.«union»cost() }
export function paint(value: «merged»Swatch) { return value.code + value.rgb }""",
}, dispatch() + [
    definition("import", "imported", label="named import"),
    definition("ink", "imported", label="imported function"),
    definition("union", "left", "right", label="union members"),
    definition("merged", "mergeA", "mergeB", label="merged interface"),
])


PY = fixture(["python"], {
    "palette.py": """from abc import ABC, abstractmethod

class «contract»Painter(ABC):
    @abstractmethod
    def «prototype»draw(self, n: int) -> int:
        raise NotImplementedError()

class «red»Red(Painter):
    def «redMethod»draw(self, n: int) -> int:
        return n

class «blue»Blue(Painter):
    def «blueMethod»draw(self, n: int) -> int:
        return n + 1

class Wrong:
    def draw(self, n: str) -> str:
        return n

def «imported»ink() -> int:
    return 4
""",
    "noise.py": "def ink():\n    return 9",
    "caller.py": """from palette import Red, Blue, Painter, «import»ink

def count(«param»p: Painter) -> int:
    «local»t = «use»p.«call»draw(1)
    return «localUse»t + «use2»p.draw(«ink»ink())

def once(v: Red) -> int:
    return v.«concrete»draw(1)

def cost(v: Red | Blue) -> int:
    return v.«union»draw(1)
""",
}, dispatch(unused=False) + [
    definition("import", "imported", label="named import"),
    definition("ink", "imported", label="imported function"),
    definition("union", "redMethod", "blueMethod", label="union members"),
])


RS = fixture(["rust"], {
    "Cargo.toml": '[package]\nname="shades"\nversion="0.1.0"\nedition="2021"',
    "src/palette.rs": """pub trait «contract»Painter { fn «prototype»draw(&self, n: i32) -> i32; }
pub trait «unused»Eraser { fn erase(&self); }
pub struct Red;
pub struct Blue;
impl Painter for Red {
    fn «redMethod»draw(&self, n: i32) -> i32 { n }
}
impl Painter for Blue {
    fn «blueMethod»draw(&self, n: i32) -> i32 { n + 1 }
}
pub struct Wrong;
impl Wrong { pub fn draw(&self, n: i32) -> i32 { n } }
pub fn «imported»ink() -> i32 { 4 }
""",
    "src/lib.rs": """mod palette;
use palette::{Painter, Red, «import»ink};

pub fn count(«param»p: &dyn Painter) -> i32 {
    let «local»t = «use»p.«call»draw(1);
    «localUse»t + «use2»p.draw(«ink»ink())
}
pub fn once(v: Red) -> i32 { v.«concrete»draw(1) }
""",
}, dispatch(types=False) + [
    definition("import", "imported", label="named import"),
    definition("ink", "imported", label="imported function"),
])


JAVA_API = """package colors;
public interface «contract»Painter {
    int «prototype»draw(int n);
}"""
JAVA_RED = """package colors;
public class «red»Red implements Painter {
    public int «redMethod»draw(int n) { return n; }
}"""
JAVA_USE = """package colors;
class Runner {
    int count(«typ»Painter «param»p) {
        int «local»t = «use»p.«call»draw(1);
        return «localUse»t + «use2»p.draw(2);
    }
    int once(Red v) { return v.«concrete»draw(1); }
}"""
JAVA_WRONG = """package colors;
class Wrong {
    public int draw(int n) { return n; }
}"""
JAVA_FILES = {
    "src/colors/Painter.java": JAVA_API,
    "src/colors/Red.java": JAVA_RED,
    "src/colors/Runner.java": JAVA_USE,
    "src/colors/Wrong.java": JAVA_WRONG,
    "src/colors/Eraser.java": "package colors;\npublic interface «unused»Eraser { void erase(); }",
}

JAVA = fixture(["java"], {
    **JAVA_FILES,
    "src/colors/Blue.java": """package colors;
public class «blue»Blue implements Painter {
    public int «blueMethod»draw(int n) { return n+1; }
    public int draw(String n) { return 0; }
}""",
    "src/colors/Shapes.java": """package colors;
class Shapes {
    int «strMethod»size(String s) { return 2; }
    int «numMethod»size(int n) { return 3; }
    int a() { return «strCall»size("x"); }
    int b() { return «numCall»size(3); }
}""",
}, dispatch() + [
    definition("typ","contract",label="type name"),
    definition("strCall","strMethod",label="String overload"),
    definition("numCall","numMethod",label="int overload"),
])


JVM = fixture(["java","kotlin"], {
    **JAVA_FILES,
    "src/colors/Blue.kt": """package colors
class «blue»Blue : Painter {
    override fun «blueMethod»draw(n: Int): Int = n + 1
}
fun show(v: Painter) = v.«ktCall»draw(7)
fun paint(v: Red) = v.«ktConcrete»draw(3)
""",
}, [
    definition("call","prototype",label="Java interface method"),
    definition("ktCall","prototype",label="Kotlin to Java interface"),
    definition("ktConcrete","redMethod",label="Kotlin to Java class"),
    implementation("prototype","redMethod","blueMethod",label="Java and Kotlin overrides"),
    implementation("call","redMethod","blueMethod",label="from Java call"),
    implementation("ktCall","redMethod","blueMethod",label="from Kotlin call"),
    implementation("contract","red","blue",label="Java and Kotlin types"),
    implementation("unused",label="no implementation"),
])


CS = fixture(["csharp"], {
    "Palette.cs": """namespace Colors {
    public interface «contract»IPainter { int «prototype»Draw(int n); }
    public interface «unused»IEraser { void Erase(); }
    public class «red»Red : IPainter { public int «redMethod»Draw(int n) { return n; } }
    public class «blue»Blue : IPainter { public int «blueMethod»Draw(int n) { return n + 1; } }
    public class Wrong { public int Draw(int n) { return n; } }
}""",
    "Call.cs": """namespace Colors {
    class Runner {
        int Count(IPainter «param»p) {
            int «local»t = «use»p.«call»Draw(1);
            return «localUse»t + «use2»p.Draw(2);
        }
        int Once(Red v) { return v.«concrete»Draw(1); }
    }
}""",
}, dispatch())


# A declaration/definition distinction that cannot be tested with an
# interface signature alone: the prototype and body occupy different files.
CPP = fixture(["cpp"], {
    "ink.hpp": """#pragma once
namespace ink {
int «proto»blend(int x);
int blend(const char* x);
}
""",
    "ink.cpp": """#include "ink.hpp"
int ink::«body»blend(int x) { return x; }
int ink::blend(const char*) { return 7; }
""",
    "caller.cpp": """#include "ink.hpp"
namespace wrong { int blend(int x) { return 9; } }
int run(int «param»x) {
    int «local»v = ink::«call»blend(«use»x);
    return «localUse»v + «use2»x;
}""",
    "compile_flags.txt": "-std=c++17",
}, [
    definition("call","body",label="out-of-line definition"),
    decl("call","proto"),
    definition("use","param",label="function parameter"),
    definition("localUse","local",label="local variable"),
    refs("param","use","use2"),
])


CASES = {"go":GO,"typescript":TS,"python":PY,"rust":RS,"java":JAVA,
         "java-kotlin":JVM,"csharp":CS,"cpp":CPP}
