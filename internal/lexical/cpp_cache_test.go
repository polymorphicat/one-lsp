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
