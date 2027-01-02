"""Focused Swift cases for the marker-based navigation runner."""
from .cases import decl, definition, fixture, implementation, refs, typed


SWIFT = fixture(["swift"], {
    "Sources/Ink/Pen.swift": """public struct «pen»Pen {}
public func «draw»draw(_ pen: Pen) -> Int { 1 }
func hidden() -> Int { 0 }
""",
    "Sources/Noise/Other.swift": """public func draw(_ count: Int) -> Int { count }
public func unknown() -> Int { 0 }
""",
    "Sources/App/Run.swift": """import Ink

func paint(_ «arg»brush: «type»Pen, by amount: Int) -> Int {
    let «local»value = Ink.«call»draw(«use»brush)
    if amount > 0 {
        let «shadow»value = «outer»value + amount
        return «inner»value
    }
    return «result»value + «bare»draw(«use2»brush)
}
func masked(_ Ink: Pen) -> Int { Ink.«receiver»draw(1) }
func reject() { «private»hidden(); «missing»unknown() }
""",
}, [
    definition("call", "draw", label="explicit Swift module"),
    decl("bare", "draw"),
    implementation("call", "draw", label="function body"),
    refs("draw", "call", "bare"),
    definition("type", "pen"),
    typed("use", "pen"),
    refs("arg", "use", "use2"),
    definition("outer", "local", label="initializer uses preceding scope"),
    definition("inner", "shadow"),
    refs("local", "outer", "result"),
    definition("receiver", label="parameter shadows imported module"),
    definition("private", label="internal to a different target"),
    definition("missing", label="target is not imported"),
])
