package server

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestNativePartialPreservesIndependentDiagnostics(t *testing.T) {
	root := t.TempDir()
	v := typeView{ctx: context.Background(), manifest: newManifest(""), syntax: lexical.New(root)}
	files := map[string][]byte{}
	v.read = func(name string) []byte { return files[name] }
	put := func(name, text string) string {
		path := filepath.Join(root, name)
		files[path] = []byte(text)
		uri := fileURI(path)
		if err := v.syntax.Update(uri, files[path]); err != nil {
			t.Fatal(err)
		}
		v.manifest.mark(path, protocol.Parsed)
		return uri
	}
	put("a.hpp", "int convert(int x);\nint broken = ;")
	for _, tc := range []struct {
		call string
		want bool
	}{
		{`convert("bad")`, true}, {"convert(33)", false}, {`convert("bad", )`, false},
	} {
		uri := put("x.cc", "#include \"a.hpp\"\nint f(){return "+tc.call+";}\nint broken = ;")
		_, items, ok := v.diagnostics(uri)
		var syntax, typ bool
		for _, d := range items {
			if d.Code == "syntax" {
				syntax = true
			}
			if d.Code == "native.argument" && d.Range.Start.Line == 1 {
				typ = true
			}
		}
		if !ok || !syntax || typ != tc.want {
			t.Errorf("%s: %v", tc.call, items)
		}
	}
	put("a.hpp", "int convert(int x, );")
	uri := put("x.cc", "#include \"a.hpp\"\nint f(){return convert(\"bad\");}")
	_, items, _ := v.diagnostics(uri)
	if len(items) != 0 {
		t.Fatalf("broken declaration accepted: %v", items)
	}
}
