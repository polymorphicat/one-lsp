package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const zigLib = `pub const Point = struct {
    x: i32,
    pub fn make(x: i32) Point { return .{ .x = x }; }
    pub fn shift(self: Point, dx: i32) i32 { return self.x + dx; }
    fn secret() void {}
};
pub const Color = enum { red, green };
pub fn twice(n: i32) i32 { return n + n; }
fn hidden() void {}`
const zigApp = `const api = @import("lib.zig");
const P = api.Point;
pub fn run(p: *const P) i32 {
    const q = api.Point.make(2);
    const c: api.Color = .green;
    _ = c;
    const y = p.shift(1);
    const u = P{ .x = 3 };
    _ = "🚲"; return q.shift(api.twice(y)) + u.x;
}`

func zigAt(text, pattern string) protocol.Position {
	before, _, ok := strings.Cut(text, pattern)
	if !ok {
		panic("missing marker " + pattern)
	}
	return renamePosition(before)
}

func TestZigBindingAndCache(t *testing.T) {
	const app = "file:///src/app.zig"
	const lib = "file:///src/lib.zig"
	sources := map[string]string{app: zigApp, lib: zigLib, "file:///other/lib.zig": zigLib}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, sources, cached)
		for _, tc := range []struct{ use, file, decl string }{
			{"lib.zig", lib, ""},
			{"api.Point;", app, "api ="},
			{"Point;", lib, "Point ="},
			{"P)", app, "P ="},
			{"make(2", lib, "make(x"},
			{"shift(1", lib, "shift(self"},
			{"green", lib, "green"},
			{"shift(api", lib, "shift(self"},
			{"twice(y", lib, "twice(n"},
			{"x = 3", lib, "x: i32"},
			{"x;", lib, "x: i32"},
		} {
			got := idx.Definition(app, zigAt(zigApp, tc.use))
			if len(got) != 1 || got[0].URI != tc.file || got[0].Range.Start != zigAt(sources[tc.file], tc.decl) {
				t.Errorf("cached=%t %s got %v, want %s", cached, tc.use, got, tc.decl)
			}
		}
		at := zigAt(zigApp, "shift(api")
		refs := idx.References(t.Context(), app, at, true)
		if len(refs) != 3 {
			t.Errorf("cached=%t refs %v", cached, refs)
		}
		_, _, edits, err := idx.RenameSites(t.Context(), app, at, "move", func(uri string) (string, error) { return sources[uri], nil })
		if err != nil || len(edits) != 3 {
			t.Errorf("cached=%t rename got %v %v", cached, edits, err)
		}
		if _, _, _, err := idx.RenameSites(t.Context(), app, at, "make", func(uri string) (string, error) { return sources[uri], nil }); err == nil {
			t.Error("method rename collided")
		}
		if err := idx.Update(lib, []byte(strings.ReplaceAll(zigLib, "shift", "move"))); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(app, at); len(got) != 0 {
			t.Errorf("stale definition %v", got)
		}
	}
}

func TestZigNoGuessing(t *testing.T) {
	const app = "file:///src/app.zig"
	const source = `const api = @import("lib.zig");
const other = @import("../other/lib.zig");
const dep = @import("package");
const A = B;
const B = A;
fn testIt(v: anytype) void {
    _ = api.hidden();
    _ = api.Point.secret();
    _ = other.twice(0);
    _ = dep.twice(1);
    _ = A.twice(2);
    _ = v.shift(0);
}`
	idx := namespaceProject(t, map[string]string{
		app: source, "file:///src/lib.zig": zigLib, "file:///other/lib.zig": zigLib, "file:///src/package.zig": zigLib,
	}, false)
	for _, key := range []string{"hidden(", "secret(", "twice(0", "twice(1", "twice(2", "shift(0"} {
		if got := idx.Definition(app, zigAt(source, key)); len(got) != 0 {
			t.Errorf("unexpected %s definition %v", key, got)
		}
	}
}

func TestZigCompletion(t *testing.T) {
	const uri = "file:///src/main.zig"
	for _, tc := range []struct{ fragment, want, avoid string }{
		{"api.", "Point", "hidden"},
		{"api.twi", "twice", "Point"},
		{"item.", "shift", "secret"},
		{"item.sh", "shift", "x"},
		{"ite", "item", "api"},
		{"\"api.twi", "", "twice"},
	} {
		const prefix = `const api = @import("lib.zig"); fn run(item:api.Point) void { _ = `
		src := prefix + tc.fragment + "; }"
		idx := New("/src")
		if err := idx.Update(uri, []byte(src)); err != nil {
			t.Fatal(err)
		}
		if err := idx.Update("file:///src/lib.zig", []byte(zigLib)); err != nil {
			t.Fatal(err)
		}
		items := idx.Complete(uri, src, renamePosition(prefix+tc.fragment))
		has := func(s string) bool {
			return slices.ContainsFunc(items, func(c protocol.Completion) bool { return c.Label == s })
		}
		if tc.want != "" && !has(tc.want) || has(tc.avoid) {
			t.Errorf("%q got %v", tc.fragment, items)
		}
	}
}

func TestZigLiteralChecks(t *testing.T) {
	const app = "file:///src/app.zig"
	const lib = "file:///src/lib.zig"
	const good = `const api = @import("lib.zig");
export fn check() i32 {
    const item = api.Point.make(1);
    const value: i32 = 1;
    const maybe: ?i32 = null;
    _ = maybe;
    const ok: bool = true;
    if (ok) return item.shift(value) + api.twice(2);
    return value;
}`
	const bad = `const api = @import("lib.zig");
export fn arg() i32 { return api.twice("bad"); }
export fn initValue() i32 { const value: i32 = false; return value; }
export fn ret() bool { return 7; }
export fn method() i32 { const p = api.Point.make(2); return p.shift("bad"); }
export fn nullValue() i32 {const x: i32 = null;return x;}
export fn nullResult() i32 {return null;}
export fn nullArg() i32 {return api.twice(null);}`
	for _, cached := range []bool{false, true} {
		for _, text := range []string{good, bad} {
			idx := namespaceProject(t, map[string]string{app: text, lib: zigLib}, cached)
			got := idx.ZigProblems(t.Context(), app)
			if text == good {
				if len(got) != 0 {
					t.Errorf("valid code flagged: %v", got)
				}
				continue
			}
			expected := map[protocol.Position]string{
				{Line: 1, Character: 39}:                "zig.argument",
				{Line: 2, Character: 47}:                "zig.assignment",
				{Line: 3, Character: 30}:                "zig.return",
				{Line: 4, Character: 69}:                "zig.argument",
				{Line: 5, Character: 42}:                "zig.assignment",
				zigAt(bad, "null;}\nexport fn nullArg"): "zig.return",
				zigAt(bad, "null);"):                    "zig.argument",
			}
			for _, problem := range got {
				key := problem.Range.Start
				if expected[key] != problem.Code {
					t.Errorf("unexpected problem %v", problem)
				}
				delete(expected, key)
			}
			if len(expected) != 0 {
				t.Errorf("cached=%t missing %v", cached, expected)
			}
		}
	}
}

func TestZigPayloadAndFactory(t *testing.T) {
	const app = "file:///src/app.zig"
	const lib = "file:///src/lib.zig"
	const types = `pub const Entry = struct {
    pub fn count(self: @This()) i32 { _ = self; return 0; }
};
pub fn entry() ?Entry { return null; }
pub fn Box(comptime T: type) type {
    return struct {
        value: T,
        pub fn get(self: @This()) T { return self.value; }
    };
}`
	const source = `const mod = @import("lib.zig");
pub fn read(b: mod.Box(i32)) i32 {
    if (mod.entry()) |item| { return item.count(); }
    return b.get();
}
fn other() void { _ = item.count(); _ = mod.Box.get(); }`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{app: source, lib: types}, cached)
		for _, tc := range []struct{ use, decl string }{
			{"count(); }", "count(self"},
			{"get();\n}", "get(self"},
			{"count(); _", ""},
			{"get(); }", ""},
		} {
			got := idx.Definition(app, zigAt(source, tc.use))
			if tc.decl == "" {
				if len(got) != 0 {
					t.Errorf("unexpected %s definition %v", tc.use, got)
				}
				continue
			}
			if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != zigAt(types, tc.decl) {
				t.Errorf("cached=%t %s got %v want %s", cached, tc.use, got, tc.decl)
			}
		}
	}
}

func TestZigTaggedUnionCapture(t *testing.T) {
	const app = "file:///src/app.zig"
	const lib = "file:///src/lib.zig"
	const types = `pub const Result = union(enum) {
    ok: struct { point: Point },
    failed: u8,
};
` + zigLib
	const source = `const mod = @import("lib.zig");
pub fn read(r: mod.Result) i32 {
    return switch(r){
        .ok => |res| res.point.shift(2),
        .failed => |res| res,
    };
}`
	idx := namespaceProject(t, map[string]string{app: source, lib: types}, false)
	got := idx.Definition(app, zigAt(source, "shift"))
	if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != zigAt(types, "shift(self") {
		t.Errorf("unexpected method %v", got)
	}
}
