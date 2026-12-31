package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Resolve through the same two stages as the server. An unsupported call
// may not leak a same-spelling declaration through the lexical fallback.
func cppTarget(t *testing.T, header, body string, flags ...string) {
	t.Helper()
	cppCheckTarget(t, header, body, false, flags...)
}

func cppCheckTarget(t *testing.T, header, body string, partial bool, flags ...string) {
	t.Helper()
	cppCheckFiles(t, header, body, false, partial, flags...)
}

func cppCheckFiles(t *testing.T, header, body string, headerPartial, bodyPartial bool, flags ...string) {
	t.Helper()
	const api = "file:///repo/api.hpp"
	const main = "file:///repo/main.cpp"
	idx := New("/repo")
	if err := idx.SetFallbackFlags(flags); err != nil {
		t.Fatal(err)
	}
	var expected protocol.Location
	var at protocol.Position
	files := map[string]string{api: header, main: body}
	for uri, text := range files {
		if i := strings.Index(text, "^"); i >= 0 {
			at = renamePosition(strings.ReplaceAll(text[:i], "@", ""))
		}
		if i := strings.Index(text, "@"); i >= 0 {
			expected = protocol.Location{URI: uri, Range: protocol.Range{Start: renamePosition(strings.ReplaceAll(text[:i], "^", ""))}}
		}
		text = strings.NewReplacer("^", "", "@", "").Replace(text)
		files[uri] = text
		if err := idx.Update(uri, []byte(text)); err != nil || idx.Partial(uri) != (bodyPartial && uri == main || headerPartial && uri == api) {
			t.Fatalf("parse %s: %v %v", uri, err, idx.Problems(uri))
		}
	}
	read := func(path string) []byte { return []byte(files[protocol.FileURI(path)]) }
	r, handled := idx.CPPQuery(t.Context(), main, at, "textDocument/definition", false, read)
	got := r.Locations
	if !handled {
		got = idx.Definition(main, at)
	}
	if expected.URI == "" {
		if len(got) > 0 {
			t.Fatalf("unexpected target %v", got)
		}
	} else if len(got) != 1 || got[0].URI != expected.URI || got[0].Range.Start != expected.Range.Start {
		t.Errorf("got %v, want %s:%v", got, expected.URI, expected.Range.Start)
	}
}

func TestCPPVisibilityAndMacros(t *testing.T) {
	const incl = "#include \"api.hpp\"\n"
	const use = "int use() { return ^APPLY(1); }"
	const branches = "#if OPTION\n#define APPLY(x) (x)\n#else\n#define APPLY(x) -(x)\n#endif\n"
	for _, tc := range []struct {
		name, api, source string
		flags             []string
	}{
		{"unknown macro", branches, incl + use, nil},
		{"unknown declaration", "#ifdef OPTION\nint APPLY(int);\n#endif\n", incl + use, nil},
		{"inactive macro", "#if 0\n#define APPLY(a) (a)\n#endif\n", incl + use, nil},
		{"inactive declaration", "#if 0\nint APPLY(int);\n#endif\n", incl + use, nil},
		{"inactive call", "int APPLY(int);", incl + "#if 0\n" + use + "\n#endif", nil},
		{"optional call", "int APPLY(int);", incl + "#if OPTION\n" + use + "\n#endif", nil},
		{"optional header", "int APPLY(int);", "#if OPTION\n" + incl + "#endif\n" + use, nil},
		{"late include", "int APPLY(int);", use + "\n" + incl, nil},
		{"early use", "", "int f(){return ^ANSWER;}\n#define ANSWER 12\n", nil},
		{"undef in source", "#define APPLY(a) (a)\n", incl + "#undef APPLY\n" + use, nil},
		{"undef in header", "#define APPLY(a) (a)\n#undef APPLY\n", incl + use, nil},
		{"visible before undef", "#define @APPLY(a) (a)\n", incl + use + "\n#undef APPLY\n", nil},
		{"local redefinition", "", "#define ANSWER 1\n#undef ANSWER\n#define @ANSWER 2\nint f(){return ^ANSWER;}", nil},
		{"active branch", strings.Replace(branches, "APPLY", "@APPLY", 1), incl + use, []string{"-DOPTION=1"}},
		{"inactive branch", strings.Replace(branches, "APPLY(x) -", "@APPLY(x) -", 1), incl + use, []string{"-UOPTION"}},
		{"local define", "", "#define OPTION 1\n" + strings.Replace(branches, "APPLY", "@APPLY", 1) + use, nil},
		{"shadow later variable", "int @APPLY(int);", incl + "int f(){int x=^APPLY(2); int APPLY=3; return x;}", nil},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, tc.api, tc.source, tc.flags...) })
	}
}

func TestCPPExactReceiverAndOverload(t *testing.T) {
	const inc = "#include \"api.hpp\"\n"
	for _, tc := range []struct{ name, api, body string }{
		{"member", "struct Item {int @run(int);};", "int f(Item i){return i.^run(2);}"},
		{"private", "class Item {int run(int);};", "int f(Item i){return i.^run(2);}"},
		{"protected", "class Item {protected: int run(int);};", "int f(Item i){return i.^run(2);}"},
		{"deleted", "struct Item {int run(int)=delete;};", "int f(Item i){return i.^run(2);}"},
		{"wrong arrow", "struct Item {int run(int);};", "int f(Item i){return i->^run(2);}"},
		{"pointer receiver", "struct Item {int @run(int);};", "int f(Item* i){return i->^run(2);}"},
		{"wrong dot", "struct Item {int run(int);};", "int f(Item* i){return i.^run(2);}"},
		{"const object", "struct Item {int run(int);};", "int f(const Item& i){return i.^run(2);}"},
		{"const overload", "struct Item {int run(int); int @run(int) const;};", "int f(const Item& i){return i.^run(2);}"},
		{"nonconst overload", "struct Item {int @run(int); int run(int) const;};", "int f(Item& i){return i.^run(2);}"},
		{"missing member", "struct Item {}; namespace other {struct Item {int run(int);};}", "int f(Item i){return i.^run(2);}"},
		{"qualified receiver", "struct Item {int run(int);}; namespace other {struct Item {int @run(int);};}", "int f(other::Item i){return i.^run(2);}"},
		{"namespace overload", "namespace first {int run(int); int @run(double);} namespace second {int run(double);}", "int f(){return first::^run(1.0);}"},
		{"receiver template", "template<class T> struct Item {T @run(T);};", "int f(Item<int> i){return i.^run(2);}"},
		{"explicit template", "template<class T> T @run(T); int run(double);", "int f(){return ^run<int>(2);}"},
		{"prefer non-template", "template<class T> T run(T); int @run(int);", "int f(){return ^run(2);}"},
		{"wide char", "int run(char); int @run(wchar_t);", "int f(){return ^run(L'a');}"},
		{"char", "int @run(char); int run(int);", "int f(){return ^run('a');}"},
		{"promoted char", "int run(char); int @run(int);", "int f(){return ^run(+'a');}"},
		{"negative", "int @run(int); int run(double);", "int f(){return ^run(-7);}"},
		{"long literal", "int run(int); int @run(long);", "int f(){return ^run(2L);}"},
		{"large literal", "int run(int); int run(long);", "int f(){return ^run(4294967296);}"},
		{"invalid explicit template", "int run(int);", "int f(){return ^run<int>(1);}"},
		{"missing argument", "int run(int);", "int f(){return ^run();}"},
		{"unrelated member", "struct Item {int run(int);}; struct Wrong {};", "int f(Wrong x){return x.^run(2);}"},
		{"wrong member argument count", "struct Item {int run(int);};", "int f(Item x){return x.^run(2,3);}"},
		{"missing receiver", "struct Item {int run(int);};", "int f(){return unknown.^run(2);}"},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, tc.api, inc+tc.body) })
	}
}

func TestCPPImplementationHeader(t *testing.T) {
	t.Run("late declaration", func(t *testing.T) {
		cppTarget(t, "int run(int);", "int ^run(int n){return n;}\n#include \"api.hpp\"\n")
	})
	const inc = "#include \"api.hpp\"\n"
	for _, tc := range []struct{ name, header, body string }{
		{"defined member", "struct Sink { void @write(int n); };", "void Sink::^write(int value) {}"},
		{"wrong class", "struct X { void write(int n); }; struct Sink {};", "void Sink::^write(int value) {}"},
		{"wrong parameters", "struct Sink { void write(double n); };", "void Sink::^write(int value) {}"},
		{"const overload", "struct Sink { int read(); int @read() const; };", "int Sink::^read() const {return 1;}"},
		{"namespace", "namespace stream { struct Sink{ void @write(int n); }; }", "namespace stream { void Sink::^write(int value) {} }"},
		{"nested qualifier", "namespace stream { struct Sink{ void @write(int n); }; }", "void stream::Sink::^write(int value) {}"},
		{"wrong namespace", "namespace stream {struct Sink {void write(int n);};} struct Sink {};", "void Sink::^write(int value) {}"},
		{"free overload", "int run(double); int @run(int);", "int ^run(int n){return n;}"},
		{"unknown condition", "#if FOO\nint run(int);\n#endif\n", "int ^run(int n){return n;}"},
		{"ambiguous", "int run(int); int run(int);", "int ^run(int n){return n;}"},
		{"different static", "static int run(int);", "int ^run(int n){return n;}"},
		{"forward pointer", "void @send(const char *data, unsigned int size);", "void ^send(const char *ptr, unsigned int n) {}"},
		{"missing unqualified", "struct Sink{int write(int n);};", "int Sink::write(int n){return n;} int f(){return ^write(1);}"},
		{"unrelated unqualified", "struct Sink{int write(int n);}; int @write(int n);", "int Sink::write(int n){return n;} int f(){return ^write(1);}"},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, tc.header, inc+tc.body) })
	}
}

func TestCPPQualifiedLookup(t *testing.T) {
	const incl = "#include \"api.hpp\"\n"
	for _, tc := range []struct{ name, api, use string }{
		{"same namespace", "namespace view {int @draw(int);}", "namespace view {int f(){return ^draw(2);}}"},
		{"parent namespace", "namespace view {int @draw(int);}", "namespace view::detail {int f(){return ^draw(2);}}"},
		{"relative qualification", "namespace view::detail {int @draw(int);}", "namespace view {int f(){return detail::^draw(2);}}"},
		{"nearest wins", "int draw(int); namespace view {int @draw(int);}", "namespace view {int f(){return ^draw(2);}}"},
		{"explicit global", "int @draw(int); namespace view {int draw(int);}", "namespace view {int f(){return ::^draw(2);}}"},
		{"inner overload", "int draw(double); namespace view {int draw(int); int @draw(double);}", "namespace view{int f(){return ^draw(2.0);}}"},
		{"avoid wrong namespace", "namespace view{int draw(int);}", "namespace other{int f(){return ^draw(2);}}"},
		{"member in namespace", "namespace view {struct Item{ int @draw(int); };}", "namespace view {int f(Item i){return i.^draw(2);}}"},
		{"wrong global member", "struct Item{int draw(int);}; namespace view{struct Item{};}", "namespace view {int f(Item i){return i.^draw(2);}}"},
		{"wrong nested member", "struct Item{}; struct Box{struct Item{int draw(int);};};", "int f(Item i){return i.^draw(2);}"},
		{"unknown method call", "struct Item{int draw(int);};", "#if UNKNOWN\nint f(){return Item{}.^draw(1);}\n#endif\n"},
		{"anonymous enclosing lookup", "namespace view {struct Item{int @draw(int);};}", "namespace view {namespace {int f(Item i){return i.^draw(2);}}}"},
		{"conditional access", "struct Item {\n#ifdef LOCK\nprivate:\n#endif\nint draw(int);};", "int f(Item i){return i.^draw(2);}"},
		{"optional member header", "#if UNKNOWN\nstruct Item{int draw(int);};\n#endif\n", "int f(Item i){return i.^draw(1);}"},
	} {
		t.Run(tc.name, func(t *testing.T) { cppTarget(t, tc.api, incl+tc.use) })
	}
}

func TestCPPDirectFields(t *testing.T) {
	const inc = "#include \"api.hpp\"\n"
	t.Run("optional include", func(t *testing.T) {
		cppTarget(t, "struct Slot{int data;};", "#if MISSING\n"+inc+"#endif\nint f(Slot s){return s.^data;}")
	})
	for _, tc := range []struct{ name, api, use string }{
		{"record field", "struct Slot { int @data; };", "int f(Slot s){return s.^data;}"},
		{"field owner", "struct Slot {int data;}; namespace io{struct Slot{int @data;};}", "int f(io::Slot* p){return p->^data;}"},
		{"missing field", "struct Slot{}; struct Another{int data;};", "int f(Slot s){return s.^data;}"},
		{"call field", "struct Slot {int data;};", "int f(Slot s){return s.^data();}"},
		{"private field", "class Slot {int data;};", "int f(Slot s){return s.^data;}"},
		{"receiver missing", "struct Slot {int data;};", "int f(){return missing.^data;}"},
		{"receiver shadowed", "struct Slot{int data;}; struct Another{};", "int f(Slot s){ { Another s; return s.^data; } }"},
		{"conditional field", "struct Slot{\n#if ENABLED\nint data;\n#endif\n};", "int f(Slot s){return s.^data;}"},
		{"conditional access", "struct Slot {\n#ifdef LOCK\nprivate:\n#endif\nint data;};", "int f(Slot s){return s.^data;}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cppTarget(t, tc.api, inc+tc.use)
		})
	}
}

func TestCPPRejectPartialMemberRename(t *testing.T) {
	const api = "file:///repo/api.hpp"
	const src = "file:///repo/main.cpp"
	files := map[string]string{
		api: "struct Tool { int size; int run() const; };",
		src: "#include \"api.hpp\"\nint Tool::run() const {return size;} int use(Tool x){return x.run()+x.size;}",
	}
	idx := New("/repo")
	for uri, text := range files {
		if err := idx.Update(uri, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	read := func(uri string) (string, error) { return files[uri], nil }
	for _, site := range []struct{ uri, token string }{{api, "size"}, {api, "run("}, {src, "run("}} {
		at := renamePosition(files[site.uri][:strings.Index(files[site.uri], site.token)])
		for _, name := range []string{"", "renamed"} {
			if _, _, edits, err := idx.RenameSites(t.Context(), site.uri, at, name, read); err == nil || len(edits) > 0 {
				t.Errorf("incomplete member rename accepted for %s %q -> %q: %v", site.uri, site.token, name, edits)
			}
		}
	}
}
