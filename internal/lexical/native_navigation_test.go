package lexical

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func nativeNavigationIndex(t *testing.T, files map[string]string, flags ...string) (*Index, func(string) []byte) {
	t.Helper()
	idx := New("/app", "/other")
	if err := idx.SetFallbackFlags(flags); err != nil {
		t.Fatal(err)
	}
	for path, text := range files {
		uri := protocol.FileURI(path)
		if err := idx.Update(uri, []byte(text)); err != nil || idx.Partial(uri) {
			t.Fatalf("parse %s: %v", path, err)
		}
	}
	return idx, func(path string) []byte { return []byte(files[path]) }
}

func nativePosition(t *testing.T, text, fragment string) protocol.Position {
	t.Helper()
	before, _, ok := strings.Cut(text, fragment)
	if !ok {
		t.Fatalf("missing fragment %q", fragment)
	}
	return renamePosition(before)
}

func TestCBodyRequiresVisibleUniquePrototype(t *testing.T) {
	const inc = "#include \"stream.h\"\n"
	const header = "typedef struct Packet { int size; } Packet;\nint length(Packet input);\n"
	const source = inc + "int run(Packet value) { return /* 😀 */ length(value); }"
	const body = "int length(Packet data) { return data.size; }\n"
	files := map[string]string{
		"/app/stream.h": header, "/app/run.c": source,
		"/app/impl.c": inc + body, "/app/private.c": "static " + body,
		"/app/other.c": body, "/app/late.c": body + inc,
		"/app/unrelated/stream.h": header, "/app/unrelated/impl.c": inc + body,
		"/other/impl.c": "#include \"../app/stream.h\"\n" + body,
	}
	idx, _ := nativeNavigationIndex(t, files)
	requests := map[string]protocol.Position{
		"file:///app/run.c":    nativePosition(t, source, "length"),
		"file:///app/stream.h": nativePosition(t, header, "length"),
	}
	check := func(want bool) {
		t.Helper()
		for uri, at := range requests {
			loc, ok := idx.CBody(t.Context(), uri, at, nil)
			if ok != want || ok && (loc.URI != "file:///app/impl.c" || loc.Range.Start != nativePosition(t, inc+body, "length")) {
				t.Fatalf("body from %s = %v, want match %t", uri, loc, want)
			}
			if _, ok := idx.CBody(t.Context(), uri, at, func(string, string) bool { return false }); ok {
				t.Fatal("incomplete search selected a body")
			}
			if decl := idx.Declaration(uri, at); len(decl) != 1 || decl[0].URI != "file:///app/stream.h" {
				t.Fatalf("declaration changed: %v", decl)
			}
		}
	}
	check(true)
	for _, tc := range []struct{ path, text string }{
		{"dup.c", inc + body}, {"dup.c", inc + body + body}, {"impl.c", inc + "int length(double x){ return 0; }"},
		{"impl.c", inc + "static " + body}, {"impl.c", "#if UNKNOWN\n" + inc + "#endif\n" + body},
		{"impl.c", inc + "#ifdef UNKNOWN\n" + body + "#endif\n"},
	} {
		if err := idx.Update("file:///app/"+tc.path, []byte(tc.text)); err != nil {
			t.Fatal(err)
		}
		check(false)
		if err := idx.Update("file:///app/"+tc.path, []byte(files["/app/"+tc.path])); err != nil {
			t.Fatal(err)
		}
		check(true)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, ok := idx.CBody(ctx, "file:///app/run.c", requests["file:///app/run.c"], nil); ok {
		t.Fatal("cancelled body search returned a candidate")
	}
}

func TestNativeTypesAtDeclaration(t *testing.T) {
	const types = "typedef struct Packet { int size; } Packet;\nstruct Item { Packet value; };\nPacket make(void);"
	const source = "#include \"stream.h\"\nint run(struct Packet *p, Packet q, int count, struct Item obj) { return p->size + /*😀*/ q.size + count + obj.value.size + make().size; }"
	const classes = "namespace io { struct Packet { int size; }; using Alias = Packet; }\nnamespace alt { struct Packet {}; }"
	const cpp = "#include \"stream.hpp\"\nint test(io::Packet &q, io::Alias *p) { { alt::Packet q; (void)q; } return q.size + p->size; }"
	files := map[string]string{
		"/app/stream.h": types, "/app/reader.c": source,
		"/app/stream.hpp": classes, "/app/reader.cpp": cpp,
		"/app/missing.c":    "int bad(Packet x) {return x.size;}\n#include \"stream.h\"\n",
		"/app/hidden.cpp":   "#if OPTION\n#include \"stream.hpp\"\n#endif\nint get(io::Packet x){return x.size;}",
		"/other/stream.hpp": classes,
	}
	idx, read := nativeNavigationIndex(t, files)
	for _, tc := range []struct{ at, from, dst, target string }{
		{"reader.c", "p->", "stream.h", "Packet {"},
		{"reader.c", "q.size", "stream.h", "Packet;"},
		{"reader.c", "q, int", "stream.h", "Packet;"},
		{"reader.c", "value.size", "stream.h", "Packet;"},
		{"reader.c", "make()", "stream.h", "Packet;"},
		{"reader.c", "count +", "", ""},
		{"reader.c", "size +", "", ""},
		{"reader.cpp", "q.size", "stream.hpp", "Packet { int"},
		{"reader.cpp", "p->", "stream.hpp", "Alias ="},
		{"reader.cpp", "q; }", "stream.hpp", "Packet {}"},
		{"missing.c", "x.size", "", ""},
		{"hidden.cpp", "x.size", "", ""},
	} {
		path := "/app/" + tc.at
		hits := idx.NativeTypeDefinition(t.Context(), protocol.FileURI(path), nativePosition(t, files[path], tc.from), read)
		if tc.dst == "" {
			if len(hits) != 0 {
				t.Errorf("%s %s: unexpected %v", tc.at, tc.from, hits)
			}
			continue
		}
		dst := "/app/" + tc.dst
		if len(hits) != 1 || hits[0].URI != protocol.FileURI(dst) || hits[0].Range.Start != nativePosition(t, files[dst], tc.target) {
			t.Errorf("%s %s: want %s %q, got %v", tc.at, tc.from, tc.dst, tc.target, hits)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := idx.NativeTypeDefinition(ctx, "file:///app/reader.cpp", nativePosition(t, cpp, "q.size"), func(string) []byte { t.Fatal("read after cancellation"); return nil }); len(got) > 0 {
		t.Fatal(got)
	}
}

func TestCPPImplementationFollowsDeclaredBase(t *testing.T) {
	const inc = "#include \"output.hpp\"\n"
	const base = "namespace io { struct Output { virtual int write(int count) const = 0; int flush(); }; }"
	const src = inc + "int save(const io::Output &dst){ return dst.write(2); }"
	files := map[string]string{
		"/app/output.hpp": base, "/app/use.cpp": src,
		"/app/sink.hpp":     inc + "namespace io { struct Sink : Output { int write(int x) const override {return x;} }; }",
		"/app/file.cpp":     "#include \"sink.hpp\"\nstruct File : io::Sink { int write(int y) const override {return y;} };",
		"/app/socket.cpp":   inc + "namespace net { struct Socket : public ::io::Output { int write(int z) const override {return z;} }; }",
		"/app/wrong.cpp":    inc + "namespace alt { struct Output {}; struct Different : Output {int write(int n) const {return n;}}; }",
		"/app/late.cpp":     "struct Early : io::Output {int write(int n) const {return n;}};\n" + inc,
		"/app/optional.cpp": "#if MAYBE\n" + inc + "#endif\nstruct Disabled : io::Output {int write(int n) const {return n;}};",
		"/app/unknown.cpp":  inc + "#if MAYBE\nstruct Unknown : io::Output {int write(int n) const {return n;}};\n#endif",
		"/other/socket.cpp": "#include \"../app/output.hpp\"\nstruct D : io::Output {int write(int n) const {return n;}};",
	}
	idx, read := nativeNavigationIndex(t, files)
	check := func(path, from string, want ...string) {
		t.Helper()
		out, _ := idx.CPPQuery(t.Context(), protocol.FileURI(path), nativePosition(t, files[path], from), "textDocument/implementation", false, read)
		var got []string
		for _, loc := range out.Locations {
			name := protocol.FilePath(loc.URI)
			start, _ := protocol.Offset(files[name], loc.Range.Start)
			end, _ := protocol.Offset(files[name], loc.Range.End)
			got = append(got, name+" "+files[name][start:end])
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s %s: %v, want %v", path, from, got, want)
		}
	}
	methods := []string{"/app/file.cpp write", "/app/sink.hpp write", "/app/socket.cpp write"}
	check("/app/use.cpp", "write(2)", methods...)
	check("/app/output.hpp", "write(int", methods...)
	check("/app/output.hpp", "flush")
	check("/app/use.cpp", "Output", "/app/file.cpp File", "/app/sink.hpp Sink", "/app/socket.cpp Socket")
	check("/app/use.cpp", "dst.write")
	for _, bad := range []string{"int write(double x) const", "int write(int x)", "double write(int x) const", "int write(const int &x) const", "static int write(int x) const"} {
		files["/app/bad.cpp"] = inc + "struct Bad : io::Output { " + bad + " {return x;} };"
		if err := idx.Update("file:///app/bad.cpp", read("/app/bad.cpp")); err != nil {
			t.Fatal(err)
		}
		check("/app/use.cpp", "write(2)", methods...)
	}
}

func TestCPPVirtualOverridePrefersProvenBody(t *testing.T) {
	const base = "namespace data { struct Source { virtual int fetch(int n) const = 0; }; }"
	const header = "#include \"api.hpp\"\nnamespace data { struct Buffer : Source { int fetch(int n) const override; }; }"
	const inc = "#include \"buffer.hpp\"\n"
	const body = "int data::Buffer::fetch(int count) const {return count;}"
	for _, tc := range []struct {
		name, source, duplicate string
		expectBody              bool
	}{
		{"exact", inc + body, "", true},
		{"another namespace", inc + strings.Replace(body, "data::", "other::", 1), "", false},
		{"changing cv", inc + strings.Replace(body, " const", "", 1), "", false},
		{"changing return", inc + "double" + body[3:], "", false},
		{"late include", body + "\n" + inc, "", false},
		{"unknown flag", inc + "#if OPTION\n" + body + "\n#endif\n", "", false},
		{"two bodies", inc + body, inc + body, false},
		{"unrelated same name", inc + body, body, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"/app/api.hpp": base, "/app/buffer.hpp": header,
				"/app/buffer.cpp": tc.source, "/app/extra.cpp": tc.duplicate,
			}
			idx, read := nativeNavigationIndex(t, files)
			out, _ := idx.CPPQuery(t.Context(), "file:///app/api.hpp", nativePosition(t, base, "fetch"), "textDocument/implementation", false, read)
			want := "/app/buffer.hpp"
			if tc.expectBody {
				want = "/app/buffer.cpp"
			}
			if len(out.Locations) != 1 || out.Locations[0].URI != protocol.FileURI(want) || out.Locations[0].Range.Start != nativePosition(t, files[want], "fetch") {
				t.Fatalf("got %v, want %s", out, want)
			}
		})
	}
}

func TestCPPQualifiedFunctionAndRecoveredNamespace(t *testing.T) {
	const source = "#include \"api.hpp\"\n#include \"extra.h\"\n" +
		"int use(int n) { return text::parse_detail::width(n); }\n" +
		"int bad(int n) { return text::Reader::width(n); }\n" +
		"int wrong(int n) { return text::other::width(n); }\n"
	const api = "namespace text { namespace parse_detail { int width(int value); } }\n" +
		"namespace text { struct Reader { int width(int value); }; }\n" +
		"int text::Reader::width(int value) { return value; }\n"
	// An optional namespace wrapper can produce a variable-shaped recovery
	// node with the same name as the enclosing namespace of the function.
	const extra = `#ifdef WITH_EXTRA
namespace text {
TEXT_NAMESPACE_BEGIN
namespace parse_detail {

int known(int x);
}  // namespace parse_detail
TEXT_NAMESPACE_END
}  // namespace text
#endif
`
	files := map[string]string{"/app/run.cpp": source, "/app/api.hpp": api, "/app/extra.h": extra}
	idx := New("/app")
	read := func(path string) []byte { return []byte(files[path]) }
	for path := range files {
		if err := idx.Update(protocol.FileURI(path), read(path)); err != nil {
			t.Fatal(err)
		}
	}
	const uri = "file:///app/run.cpp"
	for _, test := range []struct {
		prefix string
		match  bool
	}{
		{"text::parse_detail::", true},
		{"text::Reader::", false}, // A non-static member needs an instance.
		{"text::other::", false},
	} {
		before, _, _ := strings.Cut(source, test.prefix+"width(n)")
		at := renamePosition(before + test.prefix)
		for _, method := range []string{"textDocument/declaration", "textDocument/definition"} {
			got, handled := idx.CPPQuery(t.Context(), uri, at, method, false, read)
			if !test.match {
				if len(got.Locations) != 0 || !handled && len(idx.Definition(uri, at)) != 0 {
					t.Errorf("%s %s returned an invalid target: %+v", test.prefix, method, got)
				}
			} else if !handled || len(got.Locations) != 1 || got.Locations[0].URI != "file:///app/api.hpp" ||
				got.Locations[0].Range.Start != nativePosition(t, api, "width(") {
				t.Errorf("%s %s lost the namespace declaration: %+v", test.prefix, method, got)
			}
		}
	}
}

func TestCGuardedCrossFileCall(t *testing.T) {
	const inc = "#include \"convert.h\"\n"
	const caller = "#if defined(HAVE_FEATURE) && !defined(DISABLE_FEATURE)\n" + inc +
		"int run(int n) { return narrow(n); }\n#endif\n"
	const uri = "file:///app/client.c"
	files := map[string]string{
		"/app/client.c":  caller,
		"/app/convert.h": "int narrow(int n);\n",
		"/app/convert.c": inc + "int narrow(int n) { return n; }\n",
	}
	at := nativePosition(t, caller, "narrow")
	for _, tc := range []struct {
		name   string
		flags  []string
		active bool
	}{
		{"no build profile", nil, false},
		{"unknown disable flag", []string{"-DHAVE_FEATURE=1"}, false},
		{"explicitly enabled", []string{"-DHAVE_FEATURE=1", "-UDISABLE_FEATURE"}, true},
		{"zero still defined", []string{"-DHAVE_FEATURE=0", "-UDISABLE_FEATURE"}, true},
		{"disabled", []string{"-DHAVE_FEATURE=1", "-DDISABLE_FEATURE=0"}, false},
		{"undefined", []string{"-UHAVE_FEATURE", "-UDISABLE_FEATURE"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx, _ := nativeNavigationIndex(t, files, tc.flags...)
			decl := idx.Declaration(uri, at)
			body, ok := idx.CBody(t.Context(), uri, at, nil)
			if !tc.active {
				if ok || len(decl) != 0 || len(idx.Definition(uri, at)) != 0 {
					t.Fatalf("unexpected navigation from guarded branch: %v, %v", decl, body)
				}
				return
			}
			if len(decl) != 1 || decl[0].URI != "file:///app/convert.h" || !ok || body.URI != "file:///app/convert.c" {
				t.Fatalf("active branch: declaration %v, body %v", decl, body)
			}
		})
	}
}

func TestCFieldDeclarationInPartialHeader(t *testing.T) {
	const uri = "file:///app/state.h"
	const source = "#ifndef STATE_H\n#define STATE_H\nstruct State {\n#ifndef OMIT_STATS\n" +
		"  unsigned sent;\n#endif\n  unsigned count;\n};\nint broken = ;\n#endif\n"
	at := nativePosition(t, source, "sent")
	for _, tc := range []struct {
		name   string
		flags  []string
		active bool
	}{
		{"unknown", nil, false},
		{"included", []string{"-UOMIT_STATS"}, true},
		{"excluded", []string{"-DOMIT_STATS=1"}, false},
		{"defined as zero", []string{"-DOMIT_STATS=0"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := New("/app")
			if err := idx.SetFallbackFlags(tc.flags); err != nil {
				t.Fatal(err)
			}
			if err := idx.Update(uri, []byte(source)); err != nil || !idx.Partial(uri) {
				t.Fatalf("expected a recovering header: %v", err)
			}
			read := func(string) []byte { return []byte(source) }
			out, handled := idx.CPPQuery(t.Context(), uri, at, "textDocument/definition", false, read)
			got := out.Locations
			if !handled {
				got = idx.Definition(uri, at)
			}
			if tc.active {
				if len(got) != 1 || got[0].URI != uri || got[0].Range.Start != at {
					t.Errorf("missing active declaration: %v", got)
				}
			} else if len(got) != 0 {
				t.Errorf("unconfirmed field bound to %v", got)
			}
			if refs := idx.References(t.Context(), uri, at, false); len(refs) != 0 {
				t.Errorf("unused field has references: %v", refs)
			}
		})
	}
}

func TestCPartialFieldMacroExpansion(t *testing.T) {
	const uri = "file:///app/state.h"
	const inc = "#include \"options.h\"\n"
	const decl = "struct State { unsigned sent; };\nint broken = ;\n"
	const macro = "#define sent a,b\n"
	for _, tc := range []struct {
		name, prefix, suffix, header string
		flags                        []string
		self                         bool
	}{
		{"local", macro, "", "", nil, false},
		{"later undef", macro, "#undef sent\n", "", nil, false},
		{"possible local", "#if MAYBE\n" + macro + "#endif\n", "", "", nil, false},
		{"command line", "", "", "", []string{"-Dsent=a,b"}, false},
		{"header", inc, "", macro, nil, false},
		{"optional header", "#if MAYBE\n" + inc + "#endif\n", "", macro, nil, false},
		{"unrelated header", "", "", macro, nil, true},
		{"later header", "", inc, macro, nil, true},
		{"unrelated macro", "#define count a,b\n", "", "", nil, true},
		{"disabled macro", "#if 0\n" + macro + "#endif\n", "", "", nil, true},
		{"command line undef", "", "", "", []string{"-Dsent=a,b", "-Usent"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"/app/options.h": tc.header}
			idx, read := nativeNavigationIndex(t, files, tc.flags...)
			src := tc.prefix + decl + tc.suffix
			files["/app/state.h"] = src
			if err := idx.Update(uri, []byte(src)); err != nil || !idx.Partial(uri) {
				t.Fatalf("expected recovering header: %v", err)
			}
			at := nativePosition(t, src, "sent;")
			got, ok := idx.CPPQuery(t.Context(), uri, at, "textDocument/definition", false, read)
			if !ok || tc.self && (len(got.Locations) != 1 || got.Locations[0].URI != uri || got.Locations[0].Range.Start != at) ||
				!tc.self && len(got.Locations) != 0 {
				t.Errorf("expected self=%v, got %v (handled=%v)", tc.self, got.Locations, ok)
			}
		})
	}
}

func TestNativeSelfDefinitionNeedsLoadedHeaders(t *testing.T) {
	for _, tc := range []struct{ path, source, symbol, header string }{
		{"/app/main.cpp", "void save(int) {}\n", "save", "decl.hpp"},
		{"/app/main.cpp", "static void tick() {}\n", "tick", "decl.hpp"},
		{"/app/main.cpp", "namespace { void step() {} }\n", "step", "decl.hpp"},
		{"/app/state.h", "struct State { unsigned sent; };\nint broken = ;\n", "sent", "decl.h"},
	} {
		t.Run(tc.symbol, func(t *testing.T) {
			header := "/app/" + tc.header
			include := "#include \"" + tc.header + "\"\n"
			const inner = "/app/config.h"
			idx := New("/app")
			files := map[string]string{tc.path: include + tc.source, header: "#include \"config.h\"\n", inner: "int other;\n"}
			idx.SetManifest(func(path string) bool { _, exists := files[path]; return exists })
			read := func(path string) []byte { return []byte(files[path]) }
			at := nativePosition(t, files[tc.path], tc.symbol)
			uri := protocol.FileURI(tc.path)
			for _, path := range []string{tc.path, header, inner} {
				if err := idx.Update(protocol.FileURI(path), read(path)); err != nil {
					t.Fatal(err)
				}
				if path == tc.path && !idx.CPPNeedsImports(path, at) {
					t.Error("on-demand mode must request the include graph")
				}
				out, ok := idx.CPPQuery(t.Context(), uri, at, "textDocument/definition", false, read)
				if !ok {
					t.Fatal("unexpected lexical fallback")
				}
				if path != inner {
					if len(out.Locations) != 0 {
						t.Errorf("incomplete graph after %s: %v", path, out.Locations)
					}
				} else if len(out.Locations) != 1 || out.Locations[0].URI != uri || out.Locations[0].Range.Start != at {
					t.Errorf("complete graph: %v", out.Locations)
				}
			}
		})
	}
}
