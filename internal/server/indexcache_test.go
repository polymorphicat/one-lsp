package server

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/jvm"
)

func TestDiskIndexContentAndCorruption(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	t.Setenv("ONE_LSP_INDEX_CACHE", dir)
	write := func(name, src string) string {
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	const src = "package p\nfun target() = 1\n"
	p := write("Target.kt", src)
	uri := fileURI(write("Use.kt", "package p\nfun f() = target()\n"))
	scan := func() serverStatus {
		t.Helper()
		w := workspace{index: jvm.New()}
		w.openCache()
		defer w.cache.Close()
		w.runRoots([]string{fileURI(root)}, w.scan)
		defs := w.index.Definition(uri, jvm.Position{Line: 1, Character: 11})
		if len(defs) != 1 || defs[0].URI != fileURI(p) {
			t.Fatal(defs)
		}
		return w.stats()
	}
	if s := scan(); s.Cache.Writes != 2 {
		t.Fatal(s)
	}
	if s := scan(); s.Cache.Files.Hits != 2 || s.Cache.Writes != 0 {
		t.Fatal(s)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	// Change the declaration's position without changing length or timestamp.
	write("Target.kt", "package p\n fun target()= 1\n")
	if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(p); err != nil || st.Size() != fi.Size() || !st.ModTime().Equal(fi.ModTime()) {
		t.Fatal(st, err)
	}
	if s := scan(); s.Cache.Files.Hits != 1 || s.Cache.Writes != 1 {
		t.Fatal(s)
	}
	write("Target.kt", src)
	if s := scan(); s.Cache.Files.Hits != 2 {
		t.Fatal(s)
	}
	db, err := sql.Open("sqlite3", filepath.Join(dir, "index-v1.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	key := fileKey(p, []byte(src))
	if _, err = db.Exec("UPDATE records SET value = x'1234' WHERE key=?", key[:]); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if s := scan(); s.Cache.Files.Hits != 1 || s.Cache.Errors != 1 || s.Cache.Writes != 1 {
		t.Fatal(s)
	}
	if s := scan(); s.Cache.Files.Hits != 2 || s.Cache.Errors != 0 {
		t.Fatal(s)
	}
}

func TestSnapshotNeverOpensDiskIndex(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "index")
	t.Setenv("ONE_LSP_INDEX_CACHE", dir)
	createSnapshot(t, map[string]string{"Main.kt": "fun f() = 1", "main.go": "package main\nfunc main() {}"})
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("snapshot created cache: %v", err)
	}
}

func TestDiskIndexNamedArgumentsAndGenericResults(t *testing.T) {
	t.Setenv("ONE_LSP_INDEX_CACHE", t.TempDir())
	root := t.TempDir()
	files := map[string]string{
		"Api.kt": `package demo
fun format(number: Int = 0, label: String) {}
fun <T> echo(value: T): T = value
`,
		"Helper.java": `package demo; public class Helper { public static <T> T identity(T x) {return x;} }`,
		"Client.kt": `package demo
fun run() {
    format(label = "ok")
    format(label = "ok", number = 5)
    format(label = 15, number = 5)
    val a: Int = echo(value = "wrong")
    val b: String = Helper.identity(1)
}
`,
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	caller := fileURI(filepath.Join(root, "Client.kt"))
	for pass := 0; pass < 2; pass++ {
		w := workspace{index: jvm.New()}
		w.openCache()
		w.runRoots([]string{fileURI(root)}, w.scan)
		items := w.index.TypeProblems(t.Context(), caller, []byte(files["Client.kt"]))
		stats := w.stats()
		w.cache.Close()
		if pass == 1 && stats.Cache.Files.Hits != 3 {
			t.Fatalf("did not restore all files: %+v", stats.Cache)
		}
		if len(items) != 3 || items[0].Code != "jvm.argument" || items[0].Range.Start.Line != 4 || items[1].Code != "jvm.assignment" || items[1].Range.Start.Line != 5 || items[2].Code != "jvm.assignment" || items[2].Range.Start.Line != 6 {
			t.Fatalf("pass %d: %v", pass, items)
		}
	}
}

func TestCandidateReader(t *testing.T) {
	read := candidateReader()
	root := t.TempDir()
	path := filepath.Join(root, "source")
	for _, size := range []int{0, 128, 1 << 20, 3, 0} {
		data := make([]byte, size)
		for i := range data {
			data[i] = byte(i)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		got, err := read(path)
		if err != nil || !bytes.Equal(got, data) || cap(got) != size {
			t.Fatal(size, len(got), err)
		}
	}
	if err := os.Truncate(path, 8<<20+1); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{path, root, path + ".missing"} {
		if _, err := read(bad); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}
