package server

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPinnedSnapshotScopeAndRetry(t *testing.T) {
	root := t.TempDir()
	blob := func(data string) string {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("blob %d\x00%s", len(data), data))))
	}
	name := "a.ts"
	text := "export function hello(){}"
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(name, "export function changed(){}")
	write("other.ts", text)
	opts := func(files blobManifest) obj {
		return obj{"initializationOptions": obj{"gitBlobs": files, "snapshotRootUri": fileURI(root), "indexMode": onDemand, "status": true, "indexStatusVersion": 1}}
	}
	s := &snapshot{onProgress: func(indexProgress) {}}
	snapshotRequest(t, s, "initialize", opts(blobManifest{"../a.ts": blob(text)}), -32602)
	snapshotRequest(t, s, "initialize", opts(blobManifest{"absent.ts": blob(text)}), -32003)
	snapshotRequest(t, s, "initialize", opts(blobManifest{name: blob(text)}), 0)
	t.Cleanup(func() { s.handle.Close() })
	snapshotRequest(t, s, "initialized", nil, 0)
	query := snapshotQuery(s.uri(name), 0, 17)
	snapshotRequest(t, s, "textDocument/didOpen", query, -32602)
	snapshotRequest(t, s, "textDocument/definition", snapshotQuery(s.uri("other.ts"), 0, 17), -32602)
	snapshotRequest(t, s, "textDocument/definition", query, -32003)
	if got := s.stats(); got.Failed != 1 || got.Files != 0 || got.Coverage != "incomplete" {
		t.Fatal(got)
	}
	write(name, text)
	snapshotRequest(t, s, "textDocument/definition", query, 0)
	if got := s.stats(); got.Loaded != 1 || got.Discovered != 1 || got.Coverage != "complete" {
		t.Fatal(got)
	}
}

func TestDemandCancelAndResume(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newManifest(onDemand)
	for i := 0; i < 40; i++ {
		m.discover(fmt.Sprintf("src/%02d.go", i))
	}
	q := loadQuery{manifest: m, ctx: ctx, progress: func(string, int, int) {}, read: func(path string) {
		if m.files[path] != "" {
			t.Fatalf("duplicate read %s", path)
		}
		m.mark(path, protocol.Parsed)
		if m.loaded == 3 {
			cancel()
		}
	}}
	q.all()
	if m.loaded != 3 || m.status().Coverage != "partial" {
		t.Fatal(m.status())
	}
	q.ctx = context.Background()
	q.all()
	if m.status().Coverage != "complete" {
		t.Fatal(m.status())
	}
}

func TestPinnedTypeCheckVerifiesImportedFilesAndConfig(t *testing.T) {
	root := t.TempDir()
	inputs := map[string]string{
		"api.ts":             "export function call(n:number){}",
		"use.ts":             "import {call} from '@api'; call('bad');",
		"tsconfig.json":      `{"extends":"./tsconfig.base.json"}`,
		"tsconfig.base.json": `{"compilerOptions":{"strict":true,"paths":{"@api":["./api"]}}}`,
	}
	ids := blobManifest{}
	write := func(f, text string) {
		if err := os.WriteFile(filepath.Join(root, f), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for f, text := range inputs {
		write(f, text)
		ids[f] = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("blob %d\x00%s", len(text), text))))
	}
	s := &snapshot{}
	snapshotRequest(t, s, "initialize", obj{"initializationOptions": obj{"gitBlobs": ids, "snapshotRootUri": fileURI(root), "indexMode": onDemand}}, 0)
	defer s.handle.Close()
	snapshotRequest(t, s, "initialized", nil, 0)
	query := snapshotQuery(s.uri("use.ts"), 0, 0)
	check := func() {
		result := snapshotRequest(t, s, "textDocument/diagnostic", query, 0).(map[string]any)
		items := result["items"].([]protocol.Diagnostic)
		if len(items) != 1 || items[0].Code != "TS2345" {
			t.Fatalf("%+v", result)
		}
	}
	check()
	snapshotRequest(t, s, "textDocument/didOpen", snapshotQuery(s.uri("tsconfig.base.json"), 0, 0), -32602)
	for _, file := range []string{"api.ts", "tsconfig.json", "tsconfig.base.json"} {
		write(file, "{}")
		snapshotRequest(t, s, "textDocument/diagnostic", query, -32003)
		write(file, inputs[file])
		check()
	}
}

func TestPinnedReverseScanRejectsChangedCallerAndRetries(t *testing.T) {
	root := t.TempDir()
	blobs := blobManifest{}
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	add := func(name, src string) {
		write(name, src)
		blobs[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("blob %d\x00%s", len(src), src))))
	}
	for i := 0; i < 40; i++ {
		add(fmt.Sprintf("unused%d.ts", i), "export const unused = 0")
	}
	const caller = "import {call} from './api'; call();"
	add("api.ts", "export function call() {}")
	add("use.ts", caller)
	s := &snapshot{}
	snapshotRequest(t, s, "initialize", obj{"initializationOptions": obj{"snapshotRootUri": fileURI(root), "gitBlobs": blobs, "indexMode": onDemand, "referenceCoverageVersion": 1, "snapshotRevision": "abc"}}, 0)
	defer s.handle.Close()
	snapshotRequest(t, s, "initialized", nil, 0)
	point := snapshotQuery(s.uri("api.ts"), 0, 17)
	write("use.ts", "export const stale = true")
	snapshotRequest(t, s, "textDocument/references", point, -32003)
	if s.manifest.failed != 1 || s.manifest.lastSearch != nil {
		t.Fatal("failed scan was cached")
	}
	write("use.ts", caller)
	result := snapshotRequest(t, s, "textDocument/references", point, 0).([]protocol.Location)
	if len(result) != 2 || s.manifest.loaded != 2 || s.manifest.failed != 0 {
		t.Fatal(result, s.stats())
	}
	snapshotRequest(t, s, "oneLsp/referencesWithCoverage", point, 0)
	if s.manifest.loaded != len(blobs) {
		t.Fatal("coverage query skipped files")
	}
}

func TestCallerHintsHaveOneBoundedOwner(t *testing.T) {
	m := newManifest(onDemand)
	m.discover("use.ts")
	m.discover("api.ts")
	m.mark("api.ts", protocol.Parsed)
	q := loadQuery{manifest: m}
	search := &callerSearch{path: "api.ts", hints: map[string][]string{"api.ts": {"use.ts"}}}
	q.rememberSearch(search)
	if m.lastSearch != search || !search.ready {
		t.Fatal("missing complete search")
	}
	m.mark("api.ts", protocol.Parsed)
	if m.lastSearch != search || search.ready {
		t.Fatal("overlay must recompute live bindings")
	}
	m.discover("use.ts")
	if m.lastSearch != nil {
		t.Fatal("cold watcher did not invalidate hints")
	}
	q.rememberSearch(&callerSearch{hints: map[string][]string{"large": make([]string, 1<<19)}})
	if m.lastSearch != nil {
		t.Fatal("retained oversized hints")
	}
}
