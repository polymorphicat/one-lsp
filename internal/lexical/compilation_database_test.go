package lexical

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestLiteralCompilationCommand(t *testing.T) {
	args := compileWords(`/usr/bin/cc -D'NAME=two words'  -I"dir 1" -I dir\ 2 -U TEST -c 'file.c'`)
	if !slices.Equal(args, []string{"/usr/bin/cc", "-DNAME=two words", "-Idir 1", "-I", "dir 2", "-U", "TEST", "-c", "file.c"}) {
		t.Fatal(args)
	}
	for _, command := range []string{`cc -DTEST $(echo a)`, "cc `" + "date" + "`", "cc file.c\ncp a b", "cc file.c\x00", `cc $CFLAGS foo.c`, `cc && echo a`, `cc foo || echo a`, `cc @commands`, `cc -include flags.h`, `cc -imacros x.h`, `cc -isystem foo`, `cc -I -DX`, `cc 'bad`, `cc /tmp/foo.c; echo test`, `cc -Xclang a`, `CFLAGS=-Iroot cc a.c`} {
		if profile := (&compileCommand{Command: command}).flags(t.TempDir()); profile != nil {
			t.Errorf("accepted %q: %+v", command, profile)
		}
	}
	root := t.TempDir()
	profile := (&compileCommand{Arguments: []string{"cc", "-DMODE", "-I", "dir 1", "file.c"}, Command: `cc $(ignore)`}).flags(root)
	if profile == nil || !profile.macros["MODE"].defined || !slices.Equal(profile.dirs, []string{filepath.Join(root, "dir 1")}) {
		t.Fatalf("arguments precedence: %+v", profile)
	}
}

func TestCompilationDatabaseProfiles(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	idx := New(root, other)
	if err := idx.SetFallbackFlags([]string{"-DFALLBACK"}); err != nil {
		t.Fatal(err)
	}
	a, b, h := filepath.Join(root, "a.c"), filepath.Join(root, "b.cpp"), filepath.Join(root, "api.h")
	for _, path := range []string{a, b, h, filepath.Join(other, "a.c")} {
		if err := idx.Update(protocol.FileURI(path), []byte("int foo;")); err != nil {
			t.Fatal(err)
		}
	}
	data := []byte(`[
 {"file":"../a.c","directory":".","arguments":["cc","-DX=1","-DSHARED","-I../first","-c","../a.c"]},
 {"file":"../a.c","directory":".","command":"cc -DSHARED=1 -UX -D X=1 -I ../first -c ../a.c"},
 {"file":"../b.cpp","directory":".","command":"c++ -UX -DSHARED -I ../second -c ../b.cpp"},
 {"file":"../../external.c","directory":".","command":"cc -USHARED -c ../../external.c"}
 ]`)
	dir := filepath.Join(root, "build")
	changed, ok := idx.CompilationCommands(root, dir, data)
	if !ok || len(changed) != 3 || !slices.Contains(changed, h) || idx.CompilationState(root) != protocol.Parsed {
		t.Fatalf("changed: %v", changed)
	}
	one, two, header := idx.flagsFor(a), idx.flagsFor(b), idx.flagsFor(h)
	if !one.macros["X"].defined || two.macros["X"].defined || len(two.macros) != 2 || one.dirs[0] != filepath.Join(root, "first") || two.dirs[0] != filepath.Join(root, "second") {
		t.Fatalf("profiles %v / %v", one, two)
	}
	if len(header.macros) != 1 || !header.macros["SHARED"].defined || !header.uncertainDirs || idx.flagsFor(filepath.Join(other, "a.c")) != idx.native {
		t.Fatalf("shared headers or roots %v", header)
	}
	if idx.CompilationUsage().Files != 1 || idx.CompilationUsage().Bytes == 0 {
		t.Fatalf("usage %+v", idx.CompilationUsage())
	}
	key := indexcache.Key{42}
	before := idx.NativeCacheKey(a, key)
	if before == key || before == idx.NativeCacheKey(b, key) || idx.NativeCacheKey(filepath.Join(root, "a.go"), key) != key {
		t.Fatal("wrong cache scope")
	}
	if _, changed := idx.CompilationCommands(root, dir, data); changed {
		t.Fatal("same database invalidated")
	}
	changed, ok = idx.CompilationCommands(root, dir, []byte(strings.ReplaceAll(string(data), "first", "other")))
	if !ok || len(changed) != 0 || idx.NativeCacheKey(a, key) != before {
		t.Fatal("include graph change should preserve syntax")
	}
	changed, ok = idx.CompilationCommands(root, dir, []byte(strings.ReplaceAll(string(data), "X=1", "X=2")))
	if !ok || !slices.Equal(changed, []string{a}) || idx.NativeCacheKey(a, key) == before {
		t.Fatalf("macro change: %v", changed)
	}
	if _, ok = idx.CompilationCommands(root, root, nil); !ok || idx.CompilationUsage().Files != 0 || idx.CompilationUsage().Bytes != 0 || idx.flagsFor(h) != idx.native {
		t.Fatal("failed to release database")
	}
}

func TestCompilationDatabaseConflictsAndBounds(t *testing.T) {
	root := t.TempDir()
	idx := New(root)
	if err := idx.SetFallbackFlags([]string{"-DSTALE"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "x.c")
	for _, input := range []string{"", "null", "[{}]", "[]{}", "{", `[{"file":"x.c","arguments":0}]`, strings.Repeat(" ", 8<<20) + "[]", "[" + strings.Repeat(`{"file":"x.c","command":"cc -DX"},`, 32768) + `{"file":"x.c","command":"cc -DX"}]`} {
		idx.CompilationCommands(root, root, []byte(input))
		if idx.CompilationState(root) != protocol.Failed || idx.flagsFor(path) != unknownCommand || idx.CompilationUsage().Bytes > 4096 {
			t.Fatalf("invalid database accepted or retained (%d bytes)", len(input))
		}
	}
	for _, input := range []string{
		`[{"file":"x.c","command":"cc -DX"},{"file":"x.c","command":"cc -UX"}]`,
		`[{"file":"x.c","command":"cc -UX"},{"file":"x.c","command":"cc -DX"}]`,
		`[{"file":"x.c","command":"cc @file"}]`,
	} {
		idx.CompilationCommands(root, root, []byte(input))
		if idx.CompilationState(root) != protocol.Partial || idx.flagsFor(path) != unknownCommand || len(idx.flagsFor(filepath.Join(root, "x.h")).macros) != 0 {
			t.Errorf("command leaked for %s", input)
		}
	}
}

func TestCompileStandardHeaderAgreementAndCache(t *testing.T) {
	root := t.TempDir()
	idx := New(root)
	h := filepath.Join(root, "shared.h")
	a := filepath.Join(root, "a.cpp")
	b := filepath.Join(root, "b.cpp")
	for _, path := range []string{a, b, h} {
		if err := idx.Update(protocol.FileURI(path), []byte("int f();")); err != nil {
			t.Fatal(err)
		}
	}
	use := func(standard string) []string {
		commands := []byte(`[
			{"file":"a.cpp","directory":".","command":"c++ -std=c++17 -c a.cpp"},
			{"file":"b.cpp","directory":".","arguments":["c++","-std=` + standard + `","-c","b.cpp"]}]`)
		paths, ok := idx.CompilationCommands(root, root, commands)
		if !ok {
			t.Fatal("standard command rejected")
		}
		return paths
	}
	use("gnu++17")
	var raw indexcache.Key
	key := func(p string) indexcache.Key { return idx.NativeCacheKey(p, raw) }
	original := key(h)
	if original == raw || original != key(a) || original != key(b) {
		t.Fatal("equivalent standards must share their preprocessor state")
	}
	changed := use("c++14")
	if !slices.Contains(changed, h) || !slices.Contains(changed, b) || slices.Contains(changed, a) || key(h) == original || key(b) == original || key(a) != original {
		t.Fatalf("standard change did not isolate translation units: %v", changed)
	}
	if _, known := idx.flagsFor(h).macros["__cplusplus"]; known {
		t.Fatal("conflicting translation units selected a header dialect")
	}
}
