package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestDeclarationIdentity(t *testing.T) {
	// Mix a production package, internal tests and a directory containing
	// only an external test. All columns after the emoji count UTF-16 units.
	files := map[string]string{
		"go.mod":  "module example.net/demo\n\ngo 1.26\n",
		"go.work": "go 1.26\n\nuse .\n",
		"api.go": `package demo
type Store[T comparable] interface { Fetch() T; Close() }
type DB[T comparable] struct{ Value T }
func (d *DB[T]) Fetch() T { return d.Value }
func (*DB[T]) Close() {}
type Other struct{}
func (*Other) Fetch() int { return 42 }
func read(d *DB[int]) { /* 🐚 */ d.Fetch() }
`,
		"extra_test.go": `package demo
func example(d *DB[int], a Store[int], b Store[string], x *Other) {
    d.Fetch()
    a.Fetch()
    b.Fetch()
    x.Fetch()
}
`,
		"testonly/read_test.go": `package testonly_test
import "example.net/demo"
func example(d *demo.DB[int]) { d.Fetch() }
`,
	}
	dir := t.TempDir()
	for file, body := range files {
		file = filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	at := func(file string, line int) point {
		prefix, _, ok := strings.Cut(strings.Split(files[file], "\n")[line], "Fetch")
		if !ok {
			t.Fatal(file, line)
		}
		return point{file, line, len(utf16.Encode([]rune(prefix)))}
	}
	caller, expected := at("api.go", 7), at("api.go", 3)
	var probes []probe
	for _, site := range []point{at("extra_test.go", 2), at("extra_test.go", 3), at("extra_test.go", 4), at("extra_test.go", 5), at("testonly/read_test.go", 2)} {
		probes = append(probes, probe{caller, expected, site, "Fetch"})
	}
	evaluate := func() (result, error) {
		input, err := json.Marshal(probes)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		var rows result
		if err := run(dir, bytes.NewReader(input), &buf); err != nil {
			return rows, err
		}
		err = json.Unmarshal(buf.Bytes(), &rows)
		return rows, err
	}
	rows, err := evaluate()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"same", "concrete-interface", "generic-concrete-interface", "other", "same"}
	if len(rows.Rows) != len(want) {
		t.Fatal(rows)
	}
	for i, relation := range want {
		if rows.Rows[i].Relation != relation {
			t.Errorf("probe %d: got %v, want %s", i, rows.Rows[i], relation)
		}
	}
	probes[0].Expected.Character++
	if _, err = evaluate(); err == nil {
		t.Error("accepted a different declaration position")
	}
}

func TestOffsets(t *testing.T) {
	if got, err := offset("α🐚a", 3); err != nil || got != len("α🐚") {
		t.Fatal(got, err)
	}
	for _, column := range []int{-1, 2, 4} {
		if _, err := offset("α🐚a", column); err == nil {
			t.Error("accepted invalid token column", column)
		}
	}
}
