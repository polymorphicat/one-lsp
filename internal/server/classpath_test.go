package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/testjar"
)

func TestClasspathReload(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	t.Setenv("ONE_LSP_CACHE", cache)
	t.Setenv("ONE_LSP_INDEX_CACHE", t.TempDir())
	t.Setenv("MAVEN_REPO_LOCAL", t.TempDir())
	t.Setenv("GRADLE_USER_HOME", t.TempDir())
	file := filepath.Join(root, "Use.kt")
	src := "package test\nimport lib.Library\nfun f() = Library.make(2)\n"
	if err := os.WriteFile(file, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	s := session{workspace: workspace{index: jvm.New(), open: map[string]document{}}}
	call := func(method string, params any) any {
		t.Helper()
		data, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		out, failure := s.dispatch(request{Method: method, Params: data})
		if failure != nil {
			t.Fatal(method, failure)
		}
		return out
	}
	uri := fileURI(root)
	call("initialize", map[string]string{"rootUri": uri})
	defer s.cache.Close()
	report := func() ClasspathReport { return call("oneLsp/classpath", nil).(map[string]ClasspathReport)[uri] }
	if report().Classes != 0 {
		t.Fatal(report())
	}
	build := filepath.Join(root, "build.gradle.kts")
	if err := os.WriteFile(build, []byte(`dependencies { api("demo:core:1") }`), 0644); err != nil {
		t.Fatal(err)
	}
	notify := func(path string) {
		call("workspace/didChangeWatchedFiles", map[string]any{"changes": []any{map[string]any{"uri": fileURI(path), "type": 2}}})
	}
	notify(build)
	if len(report().Missing) != 1 {
		t.Fatal(report())
	}
	path := filepath.Join(cache, "demo/core/1/core-1.jar")
	testjar.Write(t, path, map[string][]byte{"lib/Library.class": testjar.Class("lib/Library", "java/lang/Object")})
	if err := os.WriteFile(strings.TrimSuffix(path, ".jar")+".pom", []byte("<project/>"), 0644); err != nil {
		t.Fatal(err)
	}
	call("oneLsp/reloadClasspath", nil)
	if report().Classes != 1 || report().Jars != 1 || len(report().Issues) > 0 {
		t.Fatal(report())
	}
	catalogBytes := s.stats().IndexMemory.SharedJVM
	if catalogBytes == 0 {
		t.Fatal("empty JAR estimate")
	}
	call("oneLsp/reloadClasspath", nil)
	if s.stats().IndexMemory.SharedJVM != catalogBytes {
		t.Fatal("reload counted the class directory twice")
	}
	defs := func() []jvm.Location {
		return call("textDocument/definition", params{Document: document{URI: fileURI(file)}, Position: jvm.Position{Line: 2, Character: 18}}).([]jvm.Location)
	}
	hits := defs()
	if len(hits) != 1 || !strings.HasPrefix(hits[0].URI, "one-lsp:/") {
		t.Fatal(hits)
	}
	text := call("oneLsp/readClass", map[string]string{"uri": hits[0].URI}).(string)
	if !strings.Contains(text, "make(int arg0)") {
		t.Fatal(text)
	}
	call("textDocument/didOpen", params{Document: document{URI: hits[0].URI, Text: text}})
	if s.stats().IndexMemory.SharedJVM <= catalogBytes {
		t.Fatal("signature cache missing")
	}
	if len(s.open) != 0 {
		t.Fatal("kept a second copy of a virtual document")
	}
	if err := os.WriteFile(build, nil, 0644); err != nil {
		t.Fatal(err)
	}
	notify(build)
	if report().Classes != 0 || len(defs()) != 0 || s.stats().IndexMemory.SharedJVM != 0 {
		t.Fatal("stale classpath", report())
	}
	if _, failure := s.dispatch(request{Method: "oneLsp/readClass", Params: json.RawMessage(`{"uri":"file:///missing"}`)}); failure == nil {
		t.Fatal("accepted arbitrary URI")
	}
}
