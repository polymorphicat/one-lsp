"""Additional cases for empty and multi-location declarations and binding changes."""

from .cases import fixture, definition, decl, implementation, refs, typed


MERGED = fixture(["typescript"], {
    "tsconfig.json": '{"compilerOptions":{"strict":true,"target":"ES2022","module":"commonjs"}}',
    "models.ts": """export interface «first»Card { title: string }
export interface «second»Card { stars: number }
export class Unrelated { ghost() { return "x" } }
export const spare = 1
export function other() { return spare }
""",
    "caller.ts": """import { Card } from "./models"
const «unusedLocal»spare = 9
export function title(c: «type»Card) { return «value»c.title }
export function invalid(c: Card) { return c.«missing»ghost() }
""",
}, [
    definition("type", "first", "second", label="merged interface"),
    decl("type", "first", "second"),
    typed("value", "first", "second"),
    definition("missing", label="member only on an unrelated class"),
    decl("missing"),
    typed("missing"),
    implementation("missing", label="no member on the receiver"),
    refs("unusedLocal"),
])

OPTIONAL = fixture(["python"], {
    "current.py": "def «new»parse(text): return text.strip()",
    "legacy.py": "def «old»parse(text): return text",
    "noise.py": "def parse(text): return 0",
    "shim.py": """try:
    from current import parse
except ImportError:
    from legacy import parse
""",
    "caller.py": """from shim import «bound»parse as decode
import shim
a = «direct»decode("ink")
b = shim.«attribute»parse("ink")
""",
}, [
    definition("bound", "new", "old", label="static alternatives at a re-export"),
    definition("direct", "new", "old", label="local alias of an optional import"),
    definition("attribute", "new", "old", label="two explicit import paths"),
    decl("direct", "new", "old"),
    decl("attribute", "new", "old"),
])

EMBEDDED = fixture(["go"], {
    "go.mod": "module example.org/device\n\ngo 1.24.0",
    "source.go": """package device
type Input interface { «input»Read() int }
type First interface {
    Input
    Reset()
}
type File struct{}
func (File) «read»Read() int { return 42 }
func (File) Reset() {}
type Socket struct{}
func (Socket) Read() int { return 7 }
""",
    "caller.go": """package device
func one(input First) int { return input.«readUse»Read() }
""",
}, [
    definition("readUse", "input", label="promoted interface method"),
    decl("readUse", "input"),
    implementation("readUse", "read", label="receiver must also implement Reset"),
])

BOUNDARIES = {
    "typescript-merged": MERGED,
    "python-optional": OPTIONAL,
    "go-embedded": EMBEDDED,
}
