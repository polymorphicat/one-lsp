package server

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const goPackageModule = "module example.dev/app\ngo 1.24\n"
const goPackageUse = `package client
import (
 a "example.dev/app/build"
 b "dep.dev/compiler/target"
 c "example.dev/app/cmd/out"
)
var _ = a.Read
var _ = b.Read
var _ = c.Read
`
const goPackageAPI = "package lib\nfunc Read() {}"

var goPackageDecls = []string{"build/lib.go", "vendor/dep.dev/compiler/target/lib.go", "cmd/out/lib.go"}
var goPackageIgnored = []string{"build/generated/lib.go", "sub/build/generated/src/Lib.java", "build/Lib.kt", "cmd/out/Other.java", "node_modules/bad/build/lib.go", "build/target/lib.go", ".git/lib.go", "target/nested/deeper.go"}

func writeGoPackageFixture(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{"go.mod": goPackageModule, "client.go": goPackageUse}
	write := func(name, text string) {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range goPackageDecls {
		files[name] = goPackageAPI
	}
	for name, text := range files {
		write(name, text)
	}
	for _, name := range goPackageIgnored {
		write(name, goPackageAPI)
	}
	return files
}

func TestGoPackagesNamedLikeOutputDirectories(t *testing.T) {
	for _, mode := range []string{onDemand, "preload"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			writeGoPackageFixture(t, root)
			path := func(name string) string { return filepath.Join(root, filepath.FromSlash(name)) }
			s := &session{workspace: *memoryWorkspace(&Pool{})}
			t.Cleanup(s.close)
			var init params
			init.RootURI = fileURI(root)
			init.Options.IndexMode = mode
			init.Options.Languages = []string{"go", "java", "kotlin"}
			init.Options.DisableCache = true
			if _, fail := s.initialize(init); fail != nil {
				t.Fatal(fail)
			}
			call := fileURI(path("client.go"))
			query := func(method, uri string, line, col int) []protocol.Location {
				t.Helper()
				p := params{Document: document{URI: uri}, Position: protocol.Position{Line: uint32(line), Character: uint32(col)}}
				result, fail := s.query(request{Method: "textDocument/" + method}, p)
				if fail != nil {
					t.Fatal(fail)
				}
				return result.([]protocol.Location)
			}
			check := func(line int) {
				t.Helper()
				for i, name := range goPackageDecls {
					want := fileURI(path(name))
					got := query("definition", call, i+6, 10)
					if len(got) != 1 || got[0].URI != want || int(got[0].Range.Start.Line) != line {
						t.Fatalf("%s: %+v", name, got)
					}
					refs := query("references", want, line, 5)
					if len(refs) != 1 || refs[0].URI != call || int(refs[0].Range.Start.Line) != i+6 {
						t.Fatalf("references to %s: %+v", name, refs)
					}
				}
			}
			check(1)
			for _, name := range goPackageIgnored {
				s.watchedFile(fileURI(path(name)), false)
				if s.inScope(path(name)) || s.manifest.known(path(name)) {
					t.Errorf("included %s", name)
				}
			}
			for _, name := range goPackageDecls {
				s.changeDocument("textDocument/didOpen", params{Document: document{URI: fileURI(path(name)), Text: "\n" + goPackageAPI, Version: 1}})
			}
			check(2)
			for _, name := range goPackageDecls {
				s.changeDocument("textDocument/didClose", params{Document: document{URI: fileURI(path(name))}})
			}
			check(1)
			s.watchedFile(fileURI(path("go.mod")), true)
			if got := query("definition", call, 6, 10); len(got) != 0 {
				t.Fatalf("removed module resolved: %v", got)
			}
			for _, name := range goPackageDecls {
				s.watchedFile(fileURI(path(name)), false)
				if s.manifest.known(path(name)) {
					t.Fatal("missing module enabled output", name)
				}
			}
			s.watchedFile(fileURI(path("go.mod")), false)
			check(1)
			lib := fileURI(path(goPackageDecls[0]))
			s.watchedFile(lib, true)
			if got := query("definition", call, 6, 10); len(got) != 0 {
				t.Fatalf("deleted package resolved: %v", got)
			}
			s.watchedFile(lib, false)
			check(1)
		})
	}
}

func TestGoOutputPackagesInPinnedSnapshot(t *testing.T) {
	root := t.TempDir()
	files := writeGoPackageFixture(t, root)
	blobs := blobManifest{}
	for name, text := range files {
		blobs[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("blob %d\x00%s", len(text), text))))
	}
	init := func(blobs blobManifest) obj {
		return obj{"initializationOptions": obj{"snapshotRootUri": fileURI(root), "gitBlobs": blobs, "indexMode": onDemand}}
	}
	s := &snapshot{}
	snapshotRequest(t, s, "initialize", init(blobManifest{"build/lib.go": blobs["build/lib.go"]}), -32602)
	snapshotRequest(t, s, "initialize", init(blobs), 0)
	defer s.handle.Close()
	snapshotRequest(t, s, "initialized", nil, 0)
	for i, name := range goPackageDecls {
		got := snapshotRequest(t, s, "textDocument/definition", snapshotQuery(s.uri("client.go"), i+6, 10), 0).([]protocol.Location)
		if len(got) != 1 || got[0].URI != s.uri(name) {
			t.Fatalf("%s: %+v", name, got)
		}
		refs := snapshotRequest(t, s, "textDocument/references", snapshotQuery(s.uri(name), 1, 5), 0).([]protocol.Location)
		if len(refs) != 1 || refs[0].URI != s.uri("client.go") {
			t.Fatalf("%s: %+v", name, refs)
		}
	}
	for _, name := range goPackageIgnored {
		snapshotRequest(t, s, "textDocument/definition", snapshotQuery(s.uri(name), 1, 5), -32602)
	}
}

func TestGoOutputPackageDiscoveredBeforeModule(t *testing.T) {
	root := t.TempDir()
	s := &session{workspace: *memoryWorkspace(&Pool{})}
	t.Cleanup(s.close)
	var init params
	init.RootURI = fileURI(root)
	init.Options.Languages = []string{"go"}
	init.Options.IndexMode = onDemand
	init.Options.DisableCache = true
	if _, fail := s.initialize(init); fail != nil {
		t.Fatal(fail)
	}
	dir := filepath.Join(root, "lib", "build")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "api.go")
	if err := os.WriteFile(file, []byte(goPackageAPI), 0600); err != nil {
		t.Fatal(err)
	}
	s.watchedFile(fileURI(file), false)
	if s.manifest.known(file) || s.inScope(file) {
		t.Fatal("output enabled outside Go module")
	}
	mod := filepath.Join(root, "go.mod")
	if err := os.WriteFile(mod, []byte(goPackageModule), 0600); err != nil {
		t.Fatal(err)
	}
	s.watchedFile(fileURI(mod), false)
	if !s.manifest.known(file) || !s.inScope(file) {
		t.Fatal("module creation failed to expose package")
	}
	other := tsSession(t, root, "java")
	if other.inScope(file) || other.manifest.known(file) {
		t.Fatal("Go package visible in Java-only session")
	}
	if _, fail := s.rescan(); fail != nil {
		t.Fatal(fail)
	}
	if !s.manifest.known(file) {
		t.Fatal("lost package on rescan")
	}
}

func TestGoOutputDoesNotFollowWatchedSymlinks(t *testing.T) {
	root, external := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(goPackageModule), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, "lib.go"), []byte(goPackageAPI), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(root, "build")); err != nil {
		t.Skip(err)
	}
	s := tsSession(t, root, "go")
	file := filepath.Join(root, "build", "lib.go")
	s.watchedFile(fileURI(file), false)
	if s.inScope(file) || s.manifest.known(file) {
		t.Fatal("followed symlink through ignored output")
	}
}
