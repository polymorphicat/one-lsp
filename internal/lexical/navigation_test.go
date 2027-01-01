package lexical

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestStaticNavigation(t *testing.T) {
	// Mark one query and, when it should resolve, exactly one expected target.
	cases := []struct {
		title, caller, code string
		files               map[string]string
	}{
		{"JS import selects JS before TS", "entry.js", "import {f} from './f.js'; @f()", map[string]string{"f.js": "export function @f(){}", "f.ts": "export function f(){}"}},
		{"TS can reach JavaScript", "entry.ts", "import {f} from './f.js'; @f()", map[string]string{"f.js": "export function @f(){}"}},
		{"CommonJS default", "entry.cjs", "const call = require('./lib'); @call()", map[string]string{"lib.js": "function @run(){}; module.exports = run"}},
		{"JS parameter shadows import", "entry.js", "import {f} from './f.js'; function call(~f){ @f() }", map[string]string{"f.js": "export function f(){}"}},
		{"Python typed parameter", "app.py", "from lib import f\ndef run(~f: str):\n    return @f\n", map[string]string{"lib.py": "def f(): pass"}},
		{"Python package re-export", "app.py", "from pkg import f as h\n@h()", map[string]string{"pkg/__init__.py": "from .api import f", "pkg/api.py": "def @f(): pass"}},
		{"Python namespace package", "app.py", "from pkg import api as service\nservice.@fetch()", map[string]string{"pkg/api.py": "def @fetch(): pass"}},
		{"Python relative submodule", "pkg/a.py", "from . import b\nb.@ping()", map[string]string{"pkg/b.py": "def @ping(): pass"}},
		{"template function", "main.cc", "#include <lib.hpp>\nint n = alg::@twice<int>(3);", map[string]string{"include/lib.hpp": "namespace alg { template<class T> T @twice(T x){return x+x;} }"}},
		{"function inside stream operator", "src/test.cc", "#include \"internal/err.h\"\nnamespace { Stream &operator<<(Stream &out, int err){return out << api::@message(err);} }", map[string]string{"internal/err.h": "namespace api { int @message(int err); }"}},
		{"CMake includes in subdirectory", "lib/net/client.c", "#include \"math.h\"\nint n = @twice(2);", map[string]string{"lib/CMakeLists.txt": "include_directories(\"${PROJECT_SOURCE_DIR}/lib\")", "lib/math.h": "int @twice(int);", "other/math.h": "int twice(int);"}},
		{"CMake dir target", "test/main.cc", "#include <math.hpp>\nint n = @twice(2);", map[string]string{"test/CMakeLists.txt": "target_include_directories(unit PRIVATE ../helpers)", "helpers/math.hpp": "int @twice(int);"}},
		{"CMake local precedence", "test/main.cc", "#include \"math.h\"\nint n = @twice(2);", map[string]string{"test/CMakeLists.txt": "include_directories(../helpers)", "helpers/math.h": "int twice(int);", "test/math.h": "int @twice(int);"}},
		{"CMake conflicting targets", "test/main.cc", "#include <math.h>\nint n = @twice(2);", map[string]string{"test/CMakeLists.txt": "target_include_directories(a PRIVATE ../lib)\ntarget_include_directories(b PRIVATE ../other)", "lib/math.h": "int twice(int);"}},
		{"CMake other root", "test/main.cc", "#include <math.h>\nint n = @twice(2);", map[string]string{"test/CMakeLists.txt": "include_directories(../../external)", "../external/math.h": "int twice(int);"}},
		{"template base", "main.cc", "#include <lib.hpp>\nstruct D : public ::a::b::@Box<int> {};", map[string]string{"include/lib.hpp": "namespace a { namespace b {template<class T> struct @Box{ T x; };} }"}},
		{"template type parameter", "lib.hpp", "template<class ~T> struct Box{ @T x; };", map[string]string{}},
		{"macro invocation", "main.cc", "#include \"a.h\"\nvoid run(){ @CHECK(7); }", map[string]string{"a.h": "#define @CHECK(x) ((x)>0)"}},
		{"unrelated macro definitions", "main.cc", "#include \"a.h\"\nint n = @VALUE;", map[string]string{"a.h": "#ifdef DEBUG\n#define VALUE 1\n#endif\n#ifdef RELEASE\n#define VALUE 0\n#endif"}},
		{"CMake include", "CMakeLists.txt", "include(cmake/api.cmake)\n@build_it(demo)", map[string]string{"cmake/api.cmake": "function(@build_it name)\nendfunction()"}},
		{"CMake variable", "CMakeLists.txt", "set(~HELLO world)\nmessage(\"${@HELLO}\")", map[string]string{}},
		{"C macro prototype", "app.c", "#include \"a.h\"\nint main(){return @read();}", map[string]string{"a.h": "API_PUBLIC(int) @read(void);"}},
		{"C cyclic includes", "app.c", "#include \"a.h\"\nint main(){return @read();}", map[string]string{"a.h": "#include \"b.h\"\n", "b.h": "#include \"a.h\"\nint @read(void);"}},
		{"C unreferenced header", "main.c", "int main(){return @foo();}", map[string]string{"other.h": "int foo(void);"}},
		{"C conflicting headers", "main.c", "#include \"a.h\"\n#include \"b.h\"\nint main(){return @foo();}", map[string]string{"a.h": "int foo(void);", "b.h": "int foo(void);"}},
		{"C++ header and namespace", "test.cc", "#include \"api.h\"\nint main(){return api::@go();}", map[string]string{"api.h": "namespace api { int @go(); }"}},
		{"C++ namespace mismatch", "test.cc", "#include \"api.hpp\"\nint main(){return api::@go();}", map[string]string{"api.hpp": "namespace other { int go(); }"}},
		{"Rust grouped re-export", "src/main.rs", "mod api; fn main() { api::@ping(); }", map[string]string{"src/api/mod.rs": "mod detail; pub use crate::api::detail::{call as ping};", "src/api/detail.rs": "pub fn @call() {}"}},
		{"Rust child of flat module", "src/api.rs", "mod detail; pub fn run() { self::detail::@call(); }", map[string]string{"src/lib.rs": "mod api;", "src/api/detail.rs": "pub fn @call() {}"}},
		{"Rust sibling via super", "src/api/list.rs", "pub fn run() { super::detail::@call(); }", map[string]string{"src/lib.rs": "mod api;", "src/api/mod.rs": "mod detail; mod list;", "src/api/detail.rs": "pub fn @call() {}"}},
		{"Rust undeclared re-export", "src/main.rs", "mod api; fn main() { api::@ping(); }", map[string]string{"src/api/mod.rs": "pub use crate::api::detail::{call as ping};", "src/api/detail.rs": "pub fn call() {}"}},
		{"C# nested partial member", "A.cs", "namespace X; partial class Box { class Inner { int Use()=>@Run(); } }", map[string]string{"B.cs": "namespace X; partial class Box { static int @Run()=>1; }", "C.cs": "namespace X; class Else { static int Run()=>2; }"}},
		{"C# partial local shadow", "A.cs", "namespace X; partial class Box { class Inner { int Use(int ~Run)=>@Run; } }", map[string]string{"B.cs": "namespace X; partial class Box { static int Run()=>1; }"}},
		{"C# conflicting partial declarations", "A.cs", "namespace X; partial class Box { int Use()=>@Run(); }", map[string]string{"B.cs": "namespace X; partial class Box { static int Run()=>1; }", "C.cs": "namespace X; partial class Box { static int Run()=>2; }"}},
		{"PHP typed property", "A.php", "<?php namespace P; class Box { protected @Api $handler; }", map[string]string{"B.php": "<?php namespace P; interface @Api {}"}},
		{"PHP return type", "A.php", "<?php namespace P; class Box { public function get(): ?@Api {} }", map[string]string{"B.php": "<?php namespace P; interface @Api {}"}},
		{"PHP implements", "A.php", "<?php namespace P; class Box implements @Api {}", map[string]string{"B.php": "<?php namespace P; interface @Api {}"}},
		{"C# ambiguous overload", "A.cs", "using Demo; class A { int Run()=>B.@Go(1); }", map[string]string{"B.cs": "namespace Demo; class B { int Go(int n)=>n; string Go(string n)=>n; }"}},
		{"PHP require local", "app.php", "<?php require_once 'lib.php'; @run();", map[string]string{"lib.php": "<?php function @run(){}", "other.php": "<?php function run(){}"}},
		{"PHP missing include", "app.php", "<?php require_once 'missing.php'; @run();", map[string]string{"other.php": "<?php function run(){}"}},
		{"PHP static method", "app.php", "<?php use Lib\\Api; Api::@run();", map[string]string{"api.php": "<?php namespace Lib; class Api {public static function @run(){}}"}},
		{"Bash dynamic source", "a.sh", "source \"$HOME/lib.sh\"\n@run", map[string]string{"lib.sh": "run(){ true; }"}},
		{"Bash dot source", "a.sh", ". 'lib.sh'\n@run", map[string]string{"lib.sh": "@run() { true; }"}},
	}
	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			const root = "file:///demo/"
			idx := New(protocol.FilePath(root))
			var dest string
			var expected, query protocol.Position
			position := func(text string, i int) protocol.Position {
				lines := strings.Split(text[:i], "\n")
				return protocol.Position{Line: uint32(len(lines) - 1), Character: uint32(len(lines[len(lines)-1]))}
			}
			tc.files[tc.caller] = tc.code
			for path, src := range tc.files {
				marker := "@"
				if path == tc.caller {
					marker = "~"
				}
				if i := strings.Index(src, marker); i >= 0 {
					dest = root + path
					expected = position(src, i)
					src = strings.Replace(src, marker, "", 1)
				}
				if path == tc.caller {
					i := strings.Index(src, "@")
					query = position(src, i)
					src = strings.Replace(src, "@", "", 1)
				}
				if err := idx.Update(root+path, []byte(src)); err != nil {
					t.Fatal(err)
				}
			}
			hits := idx.Definition(root+tc.caller, query)
			if dest == "" {
				if len(hits) > 0 {
					t.Fatalf("unexpected jump %+v", hits)
				}
				return
			}
			if len(hits) != 1 || hits[0].URI != dest || hits[0].Range.Start != expected {
				t.Fatalf("want %s %+v, got %+v", dest, expected, hits)
			}
			for _, ref := range idx.References(context.Background(), dest, expected, false) {
				if ref.URI == root+tc.caller && ref.Range.Start == query {
					return
				}
			}
			t.Fatal("reference missing")
		})
	}
}

func TestRootsAndReplacingNamespace(t *testing.T) {
	const base = "file:///test/"
	idx := New(protocol.FilePath(base+"a"), protocol.FilePath(base+"b"))
	update := func(path, text string) {
		t.Helper()
		if err := idx.Update(base+path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	update("a/main.js", "import {f} from '../b/f.js'\nf()")
	update("b/f.js", "export function f(){}")
	if got := idx.Definition(base+"a/main.js", protocol.Position{Line: 1}); len(got) != 0 {
		t.Fatal("escaped root", got)
	}
	update("a/app.cs", "using Demo; class A { int Run()=>Tools.Call(); }")
	const decl = "namespace Demo; class Tools { public static int Call()=>1; }"
	update("a/Tools.cs", decl)
	update("b/Tools.cs", decl)
	use := func(n int) {
		t.Helper()
		got := idx.Definition(base+"a/app.cs", protocol.Position{Character: 39})
		if len(got) != n || n == 1 && got[0].URI != base+"a/Tools.cs" {
			t.Fatal(got)
		}
	}
	use(1)
	update("a/more.cs", decl)
	use(0)
	idx.Remove(base + "a/more.cs")
	use(1)
	update("a/Tools.cs", "namespace Demo; class Tools {}")
	use(0)
	for path, f := range idx.files {
		idx.Remove(f.uri)
		if idx.files[filepath.Clean(path)] != nil {
			t.Fatal("not removed", path)
		}
	}
	if len(idx.qualified) != 0 || idx.Usage("csharp").Bytes != 0 || idx.Usage("javascript").Files != 0 {
		t.Fatal("dangling declarations or memory accounting")
	}
}

func TestNativeMacroNamespacesAndAlternatives(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
		line  uint32
	}{
		{"unknown", nil, 0},
		{"defined", []string{"-DENABLED=1"}, 6},
		{"undefined", []string{"-UENABLED"}, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := New("/project")
			if err := idx.SetFallbackFlags(tc.flags); err != nil {
				t.Fatal(err)
			}
			put := func(name, src string) string {
				uri := protocol.FileURI(filepath.Join("/project", name))
				if err := idx.Update(uri, []byte(src)); err != nil {
					t.Fatal(err)
				}
				return uri
			}
			put("macros.hpp", "#define BEGIN_LIB namespace pkg { inline namespace v2 {\n#define END_LIB } }\n")
			header := put("lib.hpp", `#include "macros.hpp"
BEGIN_LIB
namespace detail { template <class T> T get() { return T(); } }
END_LIB
namespace detail { template <class T> T outside() { return T(); } }
#if ENABLED
#define APPLY(X) one(X)
#else
#define APPLY(X) two(X)
#endif
`)
			main := put("entry.cpp", `#include "lib.hpp"
int use(){return pkg::detail::get<int>();}
int bad(){return pkg::detail::outside<int>();}
int branch(){return APPLY(4);}
int unwrapped(){return detail::get<int>();}
`)
			defs := func(line, ch uint32) []protocol.Location {
				return idx.Definition(main, protocol.Position{Line: line, Character: ch})
			}
			if refs := idx.References(t.Context(), main, protocol.Position{Line: 0, Character: 11}, false); len(refs) != 1 || refs[0].URI != main || refs[0].Range.Start.Line != 0 {
				t.Fatal("include references", refs)
			}
			if hits := defs(1, 31); len(hits) != 1 || hits[0].URI != header || hits[0].Range.Start.Line != 2 {
				t.Fatal(hits)
			}
			if hits := defs(2, 31); len(hits) != 0 {
				t.Fatal(hits)
			}
			if hits := defs(4, 31); len(hits) != 0 {
				t.Fatal("namespace prefix missing", hits)
			}
			hits := defs(3, 21)
			if tc.line == 0 {
				if len(hits) != 0 {
					t.Fatal("unresolved macro alternatives", hits)
				}
			} else if len(hits) != 1 || hits[0].URI != header || hits[0].Range.Start.Line != tc.line {
				t.Fatal(hits)
			}
			for _, d := range hits {
				refs := idx.References(t.Context(), d.URI, d.Range.Start, false)
				if len(refs) != 1 || refs[0].URI != main || refs[0].Range.Start.Line != 3 {
					t.Fatal(refs)
				}
			}
			put("macros.hpp", "#define BEGIN_LIB namespace other {\n#define END_LIB }\n")
			if hits := defs(1, 31); len(hits) != 0 {
				t.Fatal("stale namespace", hits)
			}
		})
	}
}

func TestRustMacroFieldsDoNotShadowGroupedModule(t *testing.T) {
	const root = "file:///workspace/src/"
	for _, alias := range []string{"self", "self as blocks"} {
		name := "block"
		if alias != "self" {
			name = "blocks"
		}
		idx := New(protocol.FilePath(root))
		for path, text := range map[string]string{
			"lib.rs":     "mod m;",
			"m/mod.rs":   "mod block; mod list;",
			"m/block.rs": "pub struct Item; pub fn start_index(n: usize) {} fn other() { check!(a.start_index == b.start_index); }",
			"m/list.rs":  "use crate::m::block::{" + alias + ", Item};\nfn f(){ " + name + "::start_index(1); }",
		} {
			if err := idx.Update(root+path, []byte(text)); err != nil {
				t.Fatal(err)
			}
		}
		call := protocol.Position{Line: 1, Character: uint32(10 + len(name))}
		def := protocol.Position{Character: uint32(len("pub struct Item; pub fn "))}
		got := idx.Definition(root+"m/list.rs", call)
		if len(got) != 1 || got[0].URI != root+"m/block.rs" || got[0].Range.Start != def {
			t.Fatalf("%s definition %v", alias, got)
		}
		refs := idx.References(context.Background(), root+"m/block.rs", def, false)
		if len(refs) != 1 || refs[0].URI != root+"m/list.rs" || refs[0].Range.Start != call {
			t.Fatalf("%s refs %v", alias, refs)
		}
	}
}

func TestCMakeOverlayChangesHeaderResolution(t *testing.T) {
	const root = "file:///workspace/"
	idx := New(protocol.FilePath(root))
	put := func(file, text string) {
		if err := idx.Update(root+file, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	put("lib/a.h", "int value(int);")
	put("src/main.c", "#include <a.h>\nint a = value(3);")
	query := func() int { return len(idx.Definition(root+"src/main.c", protocol.Position{Line: 1, Character: 8})) }
	if query() != 0 {
		t.Fatal("guessed missing search path")
	}
	put("CMakeLists.txt", "include_directories(lib)")
	if query() != 1 {
		t.Fatal("missing search path after edit")
	}
	put("CMakeLists.txt", "include_directories(unknown)")
	if query() != 0 {
		t.Fatal("stale search path")
	}
}

func TestDocTypeReferences(t *testing.T) {
	idx := New()
	const api = "file:///demo/Api.php"
	const app = "file:///demo/App.php"
	if err := idx.Update(api, []byte("<?php namespace P; interface Api {}")); err != nil {
		t.Fatal(err)
	}
	src := `<?php namespace P;
// @var Api
/** Api
 * @phpstan-param (Closure(Api|null, Api): Api)|Api $x description Api
 * @return list<Api> Api
 */
/** @var Api[] */`
	if err := idx.Update(app, []byte(src)); err != nil {
		t.Fatal(err)
	}
	refs := idx.References(context.Background(), api, protocol.Position{Character: 29}, false)
	if len(refs) != 6 {
		t.Fatalf("expected 6 type references, got %+v", refs)
	}
	lines := strings.Split(src, "\n")
	for _, r := range refs {
		p := r.Range.Start
		if p.Line < 3 || p.Line == 3 && p.Character >= 50 || p.Line == 4 && p.Character >= 21 || lines[p.Line][p.Character:r.Range.End.Character] != "Api" {
			t.Fatalf("unexpected annotation span %+v", r)
		}
	}
}
