package golang

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestGoImpactUsesDistinctMethodsAndCompleteContracts(t *testing.T) {
	const api = `package store
type ID int
type Store interface { Fetch(ID); Close() }
type Proxy struct { Store }
type Base struct {}
func (*Base) Fetch(ID) {}
type DB struct { Base }
func (*DB) Close() {}
type Partial struct {}
func (*Partial) Fetch(ID) {}
type Wrong struct {}
func (*Wrong) Fetch(string) {}
func (*Wrong) Close() {}
`
	const client = `package client
import "demo.dev/store"
func read(s store.Store, p store.Proxy, d *store.DB, a *store.Partial, b *store.Wrong) {
 s.Fetch(0)
 p.Fetch(0)
 d.Fetch(0)
 a.Fetch(0)
 b.Fetch("")
 _ = d.Fetch
}
`
	const local = `package store
func example(s Store, d *DB) {
 s.Fetch(1)
 d.Fetch(1)
}
`
	idx, uri := example(t, map[string]string{"go.mod": "module demo.dev\ngo 1.24\n", "store/api.go": api, "store/api_test.go": local, "client.go": client})
	decl, use, test := uri("store/api.go"), uri("client.go"), uri("store/api_test.go")
	site := func(uri, text, needle string) protocol.Location {
		start := mark(t, text, needle)
		end := start
		end.Character += uint32(len("Fetch"))
		return protocol.Location{URI: uri, Range: protocol.Range{Start: start, End: end}}
	}
	iface, impl := site(decl, api, "interface { |Fetch"), site(decl, api, "(*Base) |Fetch")
	via := []protocol.Location{site(use, client, "s.|Fetch"), site(use, client, "p.|Fetch"), site(test, local, "s.|Fetch")}
	concrete := []protocol.Location{site(use, client, "d.|Fetch(0)"), site(test, local, "d.|Fetch(1)")}
	direct := append(slices.Clone(concrete), site(use, client, "_ = d.|Fetch"))
	slices.SortFunc(direct, compareLoc)
	check := func(where, other protocol.Location, refs, calls []protocol.Location) {
		t.Helper()
		got := idx.Impact(where.URI, where.Range.Start)
		if !slices.Equal(got.Direct, refs) || !slices.Equal(idx.References(where.URI, where.Range.Start, false), refs) {
			t.Errorf("direct from %v: %v, want %v", where, got.Direct, refs)
		}
		if !slices.Equal(got.Contracts, []protocol.Location{other}) || !slices.Equal(got.Related, calls) {
			t.Errorf("dispatch from %v: contracts %v calls %v, want %v %v", where, got.Contracts, got.Related, other, calls)
		}
	}
	check(iface, impl, via, concrete)
	check(impl, iface, direct, via)
	check(via[2], impl, via, concrete)
	check(concrete[1], iface, direct, via)
	idx.Update(decl, []byte(strings.Replace(api, "(*DB) Close", "(*DB) Stop", 1)), true)
	if impact := idx.Impact(use, via[0].Range.Start); len(impact.Contracts) != 0 || len(impact.Related) != 0 {
		t.Errorf("missing method left stale dispatch %+v", impact)
	}
	idx.Remove(decl)
	if impact := idx.Impact(use, via[0].Range.Start); len(impact.Direct)+len(impact.Contracts)+len(impact.Related) != 0 || !impact.Incomplete {
		t.Errorf("removed target %+v", impact)
	}
	idx.Update(decl, []byte(api), true)
	check(via[0], impl, via, concrete)
}

func TestGoImpactChecksInstantiatedMethodSets(t *testing.T) {
	const api = `package store
type Store[T comparable] interface { Fetch() T; Close() }
type DB[T comparable] struct { Value T }
func (d *DB[T]) Fetch() T { return d.Value }
func (*DB[T]) Close() {}
type Other[T comparable] struct{}
func (*Other[T]) Fetch() []T { return nil }
func (*Other[T]) Close() {}
type Numeric[N ~int] struct { Value N }
func (n *Numeric[N]) Fetch() N { return n.Value }
func (*Numeric[N]) Close() {}
`
	const use = `package client
import "demo.dev/store"
func read(s store.Store[string], d *store.DB[string], n *store.Numeric[int], other store.Store[int], more *store.DB[int]) {
 s.Fetch()
 d.Fetch()
 n.Fetch()
 other.Fetch()
 more.Fetch()
}
`
	idx, uri := example(t, map[string]string{"go.mod": "module demo.dev\ngo 1.24\n", "store/api.go": api, "client.go": use})
	decl, client := uri("store/api.go"), uri("client.go")
	if got := idx.References(client, mark(t, use, "s.|Fetch"), false); len(got) != 2 {
		t.Fatalf("all instantiations should share direct references: %v", got)
	}
	for _, tc := range []struct{ from, contract, call string }{
		{"s.|Fetch", "(d *DB[T]) |Fetch", "d.|Fetch"},
		{"d.|Fetch", "interface { |Fetch", "s.|Fetch"},
		{"n.|Fetch", "interface { |Fetch", "other.|Fetch"},
	} {
		got := idx.Impact(client, mark(t, use, tc.from))
		if got.Incomplete || len(got.Contracts) != 1 || got.Contracts[0].URI != decl || got.Contracts[0].Range.Start != mark(t, api, tc.contract) || len(got.Related) != 1 || got.Related[0].Range.Start != mark(t, use, tc.call) {
			t.Errorf("generic dispatch from %s: %+v", tc.from, got)
		}
	}
}

func TestGoImpactRejectsUnresolvedSignatures(t *testing.T) {
	const code = `package store
type Store interface { Fetch(); Put(map[string]*Missing) }
type DB struct{}
func (*DB) Fetch() {}
func (*DB) Put(map[string]*Unknown) {}
`
	idx, uri := example(t, map[string]string{"go.mod": "module demo.dev\ngo 1.24\n", "api.go": code})
	for _, from := range []string{"interface { |Fetch", "(*DB) |Fetch"} {
		got := idx.Impact(uri("api.go"), mark(t, code, from))
		if !got.Incomplete || len(got.Contracts) > 0 {
			t.Errorf("unresolved signatures treated as equal: %+v", got)
		}
	}
}

func TestGoImpactSeparatesInterfaceRelationsFromImplementations(t *testing.T) {
	const api = `package store
type Sender interface { Send(int) }
type Manager interface { Send(int); Close() }
type Wrong interface { Send(string) }
type Sink struct{}
func (Sink) Send(int) {}
`
	const use = `package client
import "demo.dev/store"
func run(a interface{ Send(int) }, s store.Sender, m store.Manager, w store.Wrong) {
 a.Send(1)
 s.Send(1)
 m.Send(1)
 w.Send("")
 store.Sink{}.Send(1)
}
`
	idx, uri := example(t, map[string]string{"go.mod": "module demo.dev\ngo 1.24\n", "store/api.go": api, "client.go": use})
	decl, client := uri("store/api.go"), uri("client.go")
	sender := mark(t, api, "Sender interface { |Send")
	sink := mark(t, api, "(Sink) |Send")
	if got := idx.Implementations(decl, sender); len(got) != 1 || got[0].Range.Start != sink {
		t.Fatal("included another interface as a concrete implementation", got)
	}
	check := func(pos protocol.Position, calls ...string) {
		t.Helper()
		impact := idx.Impact(decl, pos)
		if impact.Incomplete || len(impact.Related) != len(calls) || len(impact.Contracts) != len(calls) {
			t.Fatalf("impact from %v: %+v", pos, impact)
		}
		for i, needle := range calls {
			if hit := impact.Related[i]; hit.URI != client || hit.Range.Start != mark(t, use, needle) {
				t.Errorf("missing %s in %+v", needle, impact)
			}
		}
	}
	check(sink, "a.|Send", "s.|Send")
	check(sender, "a.|Send", "m.|Send", "Sink{}.|Send")
}

func TestGoImpactIncludesEveryCompatibleReceiver(t *testing.T) {
	const api = `package store
type Resetter[T any] interface{ Reset() }
type Sink struct{}
func (Sink) Reset() {}
`
	const use = `package client
import "demo.dev/store"
func clear(a store.Resetter[int], b store.Resetter[string]) {
 a.Reset()
 b.Reset()
}
`
	idx, uri := example(t, map[string]string{"go.mod": "module demo.dev\ngo 1.24\n", "store/api.go": api, "client.go": use})
	for range 8 {
		got := idx.Impact(uri("store/api.go"), mark(t, api, "(Sink) |Reset"))
		if len(got.Contracts) != 1 || len(got.Related) != 2 {
			t.Fatalf("receiver specializations shared a declaration: %+v", got)
		}
	}
}
