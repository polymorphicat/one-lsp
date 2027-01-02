package server

import (
	"context"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
)

// Simulate a blocked compiler without depending on scheduler timing.
func TestTSProjectBuildCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &tsProjectBuild{done: make(chan struct{}), stop: cancel}
	go func() {
		<-ctx.Done()
		close(b.done)
	}()
	m := newManifest(onDemand)
	if !tsProjectBusy.CompareAndSwap(false, true) {
		t.Fatal("unexpected live project")
	}
	p := &tsReferenceProject{pending: b, idle: time.NewTimer(tsProjectIdle)}
	m.tsProject = p
	defer m.releaseTSProject()
	v := typeView{manifest: m, projectReader: func() tsProjectReader {
		t.Fatal("incomplete program tried to read session input")
		return nil
	}}
	in := &tsInput{ctx: t.Context()}
	if _, hit := v.hotTSNavigation(in, "source.ts", tsbridge.MemberQuery{Method: "textDocument/definition"}); hit || !p.building() {
		t.Fatal("pending compilation blocked a definition")
	}
	// Cancelling one foreground reference cannot consume the result or
	// leave the process reservation unowned.
	query, stop := context.WithCancel(t.Context())
	stop()
	in.ctx = query
	if v.currentTSProject(in, nil) != nil || !p.building() || !tsProjectBusy.Load() {
		t.Fatal("cancelled wait took ownership")
	}
	m.releaseTSProject()
	select {
	case <-b.done:
	default:
		t.Fatal("release returned without joining the worker")
	}
	if m.tsProject != nil || tsProjectBusy.Load() {
		t.Fatal("cancelled build retained a slot")
	}
}

func TestTSProjectBuildRechecksInputs(t *testing.T) {
	const count = tsProjectMinCallers
	root, query := tsProjectFixture(t, count)
	previous := debug.SetMemoryLimit(-1)
	for _, diskChange := range []bool{false, true} {
		s := tsSession(t, root)
		s.ctx = t.Context()
		s.betweenBatches = func() {}
		s.changeDocument("textDocument/didOpen", query)
		v := s.typeView()
		path := filePath(query.Document.URI)
		in, _ := v.tsInput(path, false, query.Document.Text)
		v.tsParseCache(path, in)
		if v.buildTSProject(in, "") != nil {
			t.Fatal("definition warmup published an unvalidated graph")
		}
		p := s.manifest.tsProject
		if p == nil || p.pending == nil || !tsProjectBusy.Load() || p.status.Trigger != "definitions" {
			t.Fatal("missing session-owned build")
		}
		s.changeDocument("textDocument/didClose", query)
		s.changeDocument("textDocument/didOpen", query)
		if s.manifest.tsProject != p {
			t.Fatal("opening an unchanged buffer discarded the build")
		}
		var omit []string
		if diskChange {
			filename := filepath.Join(root, "caller1.ts")
			if err := os.WriteFile(filename, []byte(tsServiceOther), 0600); err != nil {
				t.Fatal(err)
			}
			omit = append(omit, fileURI(filename))
		}
		checkProjectCallers(t, s, query, count, omit...)
		if p.pending != nil || p.building() || (s.manifest.tsProject == p) == diskChange {
			t.Fatal("invalid project retained or valid one discarded")
		}
		s.close()
		if tsProjectBusy.Load() || debug.SetMemoryLimit(-1) != previous {
			t.Fatal("warmup leaked the process budget")
		}
	}
}
