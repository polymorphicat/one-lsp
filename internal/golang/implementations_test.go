package golang

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestGoImplementationUsesSelectorContract(t *testing.T) {
	const api = `package api
type Getter interface { Get() int }
type Store interface { Getter; Close() }
type Alias = Store
type Other interface { Get() int }
type Broken interface { Getter; Write(Unknown) }
`
	const impl = `package demo
import "demo.dev/api"
type GetterOnly struct{}
func (GetterOnly) Get() int {return 0}
type Body struct{}
func (Body) Get() int {return 1}
type Full struct{ Body }
func (*Full) Close() {}
type FullAgain struct{ Full }
type Direct struct{}
func (Direct) Get() int {return 2}
func (Direct) Close() {}
type Delegated struct{ api.Other }
func (Delegated) Close() {}
type Self struct{ api.Store }
type Wrong struct{}
func (Wrong) Get() string {return ""}
func (Wrong) Close() {}
`
	const use = `package demo
import "demo.dev/api"
func use(s api.Store, g api.Getter, a api.Alias, e interface{api.Getter; Close()}, b api.Broken) {
    _ = s.Get()
    _ = g.Get()
    _ = a.Get
    _ = e.Get()
    _ = b.Get()
    _ = api.Store.Get
}
`
	idx, uri := example(t, map[string]string{"go.mod": "module demo.dev\ngo 1.24\n", "api/store.go": api, "impl.go": impl, "call.go": use})
	direct, promoted, weak := "(Direct) |Get", "(Body) |Get", "(GetterOnly) |Get"
	check := func(path, source, needle string, want ...string) {
		t.Helper()
		at := mark(t, source, needle)
		got := idx.Implementations(uri(path), at)
		missing := map[protocol.Position]bool{}
		for _, marker := range want {
			missing[mark(t, impl, marker)] = true
		}
		for _, loc := range got {
			if loc.URI != uri("impl.go") || !missing[loc.Range.Start] {
				t.Errorf("%s: extraneous implementation %+v", needle, loc)
			}
			delete(missing, loc.Range.Start)
		}
		if len(missing) != 0 {
			t.Errorf("%s: missing %v, got %+v", needle, missing, got)
		}
	}
	for _, needle := range []string{"s.|Get", "a.|Get", "e.|Get", "api.Store.|Get"} {
		check("call.go", use, needle, direct, promoted)
		defs := idx.Definition(uri("call.go"), mark(t, use, needle))
		if len(defs) != 1 || defs[0].URI != uri("api/store.go") || defs[0].Range.Start != mark(t, api, "Getter interface { |Get") {
			t.Errorf("%s: changed declaration identity %+v", needle, defs)
		}
	}
	check("call.go", use, "g.|Get", direct, promoted, weak)
	check("api/store.go", api, "Getter interface { |Get", direct, promoted, weak)
	check("call.go", use, "b.|Get")
	// Type queries still include concrete wrappers delegating to interfaces.
	check("api/store.go", api, "type |Store interface", "type |Full struct", "type |FullAgain struct",
		"type |Direct struct", "type |Delegated struct", "type |Self struct")
	// A reverse query on a concrete method still returns interface declarations.
	reverse := idx.Implementations(uri("impl.go"), mark(t, impl, direct))
	if len(reverse) != 2 || reverse[0].URI != uri("api/store.go") || reverse[1].URI != uri("api/store.go") ||
		reverse[0].Range.Start != mark(t, api, "Getter interface { |Get") ||
		reverse[1].Range.Start != mark(t, api, "Other interface { |Get") {
		t.Errorf("reverse implementations %+v", reverse)
	}
	// The same selector must use a fresh contract after an edit.
	edited := []byte("package api\ntype Getter interface{ Get() int }; type Store interface { Getter }; type Alias = Store; type Other interface { Get() int }; type Broken interface{ Getter }\n")
	idx.Update(uri("api/store.go"), edited, true)
	check("call.go", use, "s.|Get", direct, promoted, weak)
}

func TestGoImplementationSelectedInterfaceInInternalTest(t *testing.T) {
	const api = `package api
type Key struct{}
type Getter interface{ Get(Key) }
type Store interface{ Getter; Close() }
type Reader struct{}
func (*Reader) Get(Key){}
type Writer struct{}
func (*Writer) Get(Key){}
func (*Writer) Close(){}
`
	const caller = "package api\nfunc run(s Store){ s.Get(Key{}) }"
	idx, uri := example(t, map[string]string{"go.mod": "module demo.dev\ngo 1.24\n", "api.go": api, "call_test.go": caller})
	got := idx.Implementations(uri("call_test.go"), mark(t, caller, "s.|Get"))
	if len(got) != 1 || got[0].URI != uri("api.go") || got[0].Range.Start != mark(t, api, "(*Writer) |Get") {
		t.Errorf("internal test receiver %+v", got)
	}
}

func TestGoImplementationSelectedGenericInterface(t *testing.T) {
	const code = `package api
type Getter[T any] interface{ Get() T }
type Service[T any] interface{ Getter[T]; Close() }
type IntService interface{ Getter[int]; Close() }
type SliceService[T any] interface{ Getter[[]T]; Close() }
type Generic[T any] struct{ data T }
func (g Generic[T]) Get() T { return g.data }
func (*Generic[T]) Close(){}
type Reader struct{}
func (Reader) Get() int { return 1 }
type Text struct{}
func (Text) Get() string { return "" }
func (Text) Close(){}
func run(s Service[int], i IntService, x SliceService[int]) { s.Get(); i.Get(); x.Get() }
`
	idx, uri := example(t, map[string]string{"go.mod": "module demo.dev\ngo 1.24\n", "api.go": code})
	for _, needle := range []string{"s.|Get", "i.|Get", "x.|Get"} {
		got := idx.Implementations(uri("api.go"), mark(t, code, needle))
		if len(got) != 1 || got[0].Range.Start != mark(t, code, "Generic[T]) |Get") {
			t.Errorf("%s: generic implementation %+v", needle, got)
		}
	}
}
