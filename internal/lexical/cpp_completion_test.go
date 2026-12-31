package lexical

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCPPCompletion(t *testing.T) {
	const (
		header = "/repo/include/api.h"
		main   = "/repo/use.cpp"
		api    = `#define BEGIN_API namespace lib {
#define END_API }
#define VISIBLE
BEGIN_API
struct VISIBLE Base { int capacity; protected: int hidden; };
class VISIBLE Value : public Base {
 int data_;
 public:
 int data() const;
 int size;
};
struct Wrong { int surprise; };
template<typename T> struct Box { T value; auto get() const -> T; };
using Wrapped = Box<Value>;
struct Pair { auto item(int) -> Value; auto item(double) -> Wrong; };
END_API
namespace other { struct Value { int data_other; }; }
`
	)
	idx := New("/repo")
	files := map[string]string{}
	update := func(path, text string) {
		files[path] = text
		if err := idx.Update(protocol.FileURI(path), []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	update(header, api)
	update("/repo/ignored.hpp", "namespace lib { struct Value { int danger; }; }")
	read := func(path string) []byte {
		if path != main && path != header {
			t.Fatalf("read unrelated file %s", path)
		}
		return []byte(files[path])
	}
	var cache NativeCompletionCache
	check := func(src string, want ...string) {
		t.Helper()
		before, after, _ := strings.Cut("#include <api.h>\n"+src, "|")
		update(main, before+after)
		items, ok := idx.CPPComplete(t.Context(), protocol.FileURI(main), renamePosition(before), read, &cache)
		var labels []string
		for _, item := range items {
			labels = append(labels, item.Label)
		}
		if !ok || !slices.Equal(labels, want) {
			t.Errorf("%s: %v (handled=%t), want %v", src, labels, ok, want)
		}
	}
	check("void f(const lib::Value& v) { /*😀*/ v.|; }", "capacity", "data", "size")
	check("void f() { auto b=lib::Wrapped(); b.value.da|(); }", "data")
	check("void f() { lib::Wrapped box; box.get().s|; }", "size")
	check("void f(lib::Box<lib::Value>* p) { p->get().d|; }", "data")
	check("void f(lib::Value* p) { p->si|; }", "size")
	check("void f(lib::Value* p) { p.si|; }")
	check("void f(lib::Value v) { { lib::Wrong v; v.s|; } }", "surprise")
	check("void f(lib::Pair p) { p.item(0).s|; }")
	check("void f() { /* v.da| */ }")
	check("void f() { auto v=v; v.da|; }")
	check("void f(lib::Value v) { v.d|; }", "data")
	check("void f(lib::Value v) { v.da|; }", "data")
	update(header, strings.Replace(api, "int data()", "int database()", 1))
	check("void f(lib::Value v) { v.da|; }", "database")
	update(header, `struct Base {int danger(); int broken();};
    class Lock : public Base {
        int danger();
        public:
        int broken() = delete;
        int save();
        int size() const;
        int state;
    };`)
	check("void f(const Lock& l) { l.|; }", "size", "state")
	check("void f(Lock& l) { l.|; }", "save", "size", "state")
	check("void f(const Lock* l) { l->|; }", "size", "state")
	update(header, "#if UNKNOWN\nstruct Maybe {int visible();};\n#endif\n")
	check("void f(Maybe& l) { l.vi|; }")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if items, _ := idx.CPPComplete(ctx, protocol.FileURI(main), protocol.Position{}, read, &cache); len(items) != 0 {
		t.Fatal("cancelled completion returned candidates")
	}
}
