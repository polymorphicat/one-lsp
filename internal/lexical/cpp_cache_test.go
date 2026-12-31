package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCPPVisibilityAfterRestore(t *testing.T) {
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	const api = "int score(int n);\nnamespace lib {int score(int n);}\n"
	const main = `namespace lib {int early(){return score(1);}}
#include "api.hpp"
namespace lib {
 int valid(){return /*😀*/score(1);}
 int missing(){return score();}
 int wrong(){return score<int>(1);}
}
`
	files := []struct{ name, text string }{{"api.hpp", api}, {"use.cpp", main}}
	idx := New("/original")
	for i, file := range files {
		uri := "file:///original/" + file.name
		if err := idx.Update(uri, []byte(file.text)); err != nil {
			t.Fatal(err)
		}
		idx.Save(uri, cache, indexcache.Key{byte(i)})
	}
	cache.Flush()
	idx = New("/copy")
	const prefix = "file:///copy/"
	for i, file := range files {
		if !idx.Restore(prefix+file.name, cache, indexcache.Key{byte(i)}) {
			t.Fatalf("restore %s", file.name)
		}
	}
	const caller = prefix + "use.cpp"
	const header = prefix + "api.hpp"
	var valid protocol.Position
	for i, line := range strings.Split(main, "\n") {
		if !strings.Contains(line, "score") {
			continue
		}
		at := renamePosition(main[:strings.Index(main, line)+strings.Index(line, "score")])
		got := idx.Definition(caller, at)
		if i == 3 {
			valid = at
			if len(got) != 1 || got[0].URI != header || got[0].Range.Start.Line != 1 {
				t.Fatal(got)
			}
		} else if len(got) != 0 {
			t.Errorf("unexpected target on line %d: %v", i, got)
		}
	}
	at := renamePosition(api[:strings.LastIndex(api, "score")])
	refs := idx.References(t.Context(), header, at, false)
	if len(refs) != 1 || refs[0].URI != caller || refs[0].Range.Start != valid {
		t.Fatal(refs)
	}
	if err := idx.Update(header, []byte(strings.ReplaceAll(api, "int n", ""))); err != nil {
		t.Fatal(err)
	}
	if got := idx.Definition(caller, valid); len(got) != 0 {
		t.Fatal("stale call arity", got)
	}
}

func TestCPPImplicitMemberAfterRestore(t *testing.T) {
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	const api = "void stop(); class Device{void stop();public:~Device();};"
	const code = "#include \"api.hpp\"\nDevice::~Device(){stop();}"
	const caller = "file:///repo/main.cpp"
	const header = "file:///repo/api.hpp"
	idx := New("/repo")
	if err := idx.Update(caller, []byte(code)); err != nil {
		t.Fatal(err)
	}
	idx.Save(caller, cache, indexcache.Key{1})
	cache.Flush()
	idx = New("/repo")
	if !idx.Restore(caller, cache, indexcache.Key{1}) {
		t.Fatal("missing caller")
	}
	actual := api
	source := func(uri string) (string, error) {
		if uri == header {
			return actual, nil
		}
		return code, nil
	}
	read := func(path string) []byte { text, _ := source(protocol.FileURI(path)); return []byte(text) }
	at := renamePosition(code[:strings.Index(code, "stop")])
	free := renamePosition(api[:strings.Index(api, "stop")])
	member := renamePosition(api[:strings.LastIndex(api, "stop")])
	for _, tc := range []struct {
		body string
		want protocol.Position
	}{
		{api, member}, {"void stop();class Device{public:~Device();};", free}, {api, member},
	} {
		actual = tc.body
		if err := idx.Update(header, []byte(actual)); err != nil {
			t.Fatal(err)
		}
		got, handled := idx.CPPQuery(t.Context(), caller, at, "textDocument/definition", false, read)
		if !handled || len(got.Locations) != 1 || got.Locations[0].URI != header || got.Locations[0].Range.Start != tc.want {
			t.Fatalf("navigation failed %v want %v", got, tc.want)
		}
		if tc.want == member {
			if refs := idx.References(t.Context(), header, free, false); len(refs) != 0 {
				t.Errorf("free function captures member %v", refs)
			}
			if _, _, edits, err := idx.RenameSites(t.Context(), caller, at, "close", source); err == nil {
				t.Errorf("unsafe rename %v", edits)
			}
			if _, _, edits, err := idx.RenameSites(t.Context(), header, free, "close", source); err == nil {
				t.Errorf("free rename edits member %v", edits)
			}
		}
	}
}
