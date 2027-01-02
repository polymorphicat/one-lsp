package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

const tsServiceModel = "export class Box { record() {} }; export class Bag { record() {} }"
const tsServiceUse = "import {Box,Bag} from './model'; new Box().record();"
const tsServiceOther = "import {Box,Bag} from './model'; new Bag().record();"

func tsProjectFixture(t *testing.T, count int) (string, params) {
	t.Helper()
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	write("tsconfig.json", `{"compilerOptions":{"strict":true},"include":["*.ts"]}`)
	model := write("model.ts", tsServiceModel)
	for i := range count {
		write(fmt.Sprintf("caller%d.ts", i), tsServiceUse)
	}
	write("unrelated.ts", tsServiceOther)
	if err := os.Mkdir(filepath.Join(root, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	write("nested/tsconfig.json", "{}")
	write("nested/other.ts", "import {Box} from '../model'; new Box().record()")
	doc := document{URI: model, Version: 1, Text: tsServiceModel}
	return root, params{Document: doc, Position: syntax.Positions([]byte(tsServiceModel))(strings.Index(tsServiceModel, "record") + 1)}
}

func checkProjectCallers(t *testing.T, s *session, p params, count int, omit ...string) {
	t.Helper()
	answer, err := s.query(request{Method: "textDocument/references"}, p)
	if err != nil {
		t.Fatal(err)
	}
	left := map[string]bool{}
	root := filepath.Dir(filePath(p.Document.URI))
	for i := range count {
		left[fileURI(filepath.Join(root, fmt.Sprintf("caller%d.ts", i)))] = true
	}
	for _, uri := range omit {
		delete(left, uri)
	}
	if p.Context.IncludeDeclaration {
		left[p.Document.URI] = true
	}
	for _, site := range answer.([]protocol.Location) {
		if !left[site.URI] {
			t.Fatalf("unexpected or repeated reference %v", site)
		}
		delete(left, site.URI)
	}
	if len(left) > 0 {
		t.Fatalf("lost %d references", len(left))
	}
}

func TestTypeScriptReferenceProjectLifecycle(t *testing.T) {
	const count = tsProjectMinCallers
	root, p := tsProjectFixture(t, count)
	original := debug.SetMemoryLimit(-1)
	s := tsSession(t, root)
	s.changeDocument("textDocument/didOpen", p)
	if s.manifest.tsProject != nil {
		t.Fatal("opening a file compiled a whole project")
	}
	checkProjectCallers(t, s, p, count)
	project := s.manifest.tsProject
	if project == nil || s.stats().TSProject == nil || project.status.Inputs < count {
		t.Fatalf("the large search did not install a same-config reference program: %+v", s.stats().TSProject)
	}
	for _, entry := range project.inputs {
		if strings.HasSuffix(entry.name, "/nested/other.ts") {
			t.Fatal("included source from nested project")
		}
	}
	checkProjectCallers(t, s, p, count)
	if s.manifest.tsProject != project || project.status.Hits == 0 {
		t.Fatal("identical search did not reuse the program")
	}
	p.Context.IncludeDeclaration = true
	checkProjectCallers(t, s, p, count)
	p.Context.IncludeDeclaration = false

	// An equally long replacement on disk is still a different input,
	// even with the same modification time and without a watcher event.
	file := filepath.Join(root, "caller11.ts")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(tsServiceOther), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	checkProjectCallers(t, s, p, count, fileURI(file))
	if s.manifest.tsProject == project {
		t.Fatal("same-sized disk change reused a stale program")
	}

	// Unsaved text overrides the disk only in its own session.
	overlay := document{URI: fileURI(file), Text: tsServiceUse, Version: 1}
	s.changeDocument("textDocument/didOpen", params{Document: overlay})
	checkProjectCallers(t, s, p, count)
	second := tsSession(t, root)
	second.changeDocument("textDocument/didOpen", p)
	checkProjectCallers(t, second, p, count, fileURI(file))
	if second.manifest.tsProject != nil || s.manifest.tsProject == nil {
		t.Fatal("second session acquired another large graph")
	}
	p.NewName = "changed"
	if r, f := s.query(request{Method: "textDocument/rename"}, p); f == nil || r != nil {
		t.Fatal("reference program authorized incomplete edits")
	}
	s.changeDocument("textDocument/didClose", params{Document: overlay})
	if s.manifest.tsProject != nil || tsProjectBusy.Load() || debug.SetMemoryLimit(-1) != original {
		t.Fatal("close did not release the project and restore the process budget")
	}
	checkProjectCallers(t, s, p, count, fileURI(file))
	if s.manifest.tsProject == nil {
		t.Fatal("could not reopen project")
	}
	s.manifest.tsProject.idle.Reset(time.Nanosecond)
	select {
	case <-s.manifest.tsProjectExpiry():
		s.manifest.releaseTSProject()
	case <-time.After(2 * time.Second):
		t.Fatal("no project expiry")
	}
	if s.manifest.tsProject != nil || s.stats().TSProject != nil || tsProjectBusy.Load() {
		t.Fatal("idle project still resident")
	}
	// A cache entry may retain an identity token, never a dangling result.
	checkProjectCallers(t, s, p, count, fileURI(file))
	s.close()
	if tsProjectBusy.Load() || debug.SetMemoryLimit(-1) != original {
		t.Fatal("workspace close left a graph reserved")
	}
}

func TestTypeScriptReferenceProjectLimits(t *testing.T) {
	const count = tsFileLimit + 5
	root, p := tsProjectFixture(t, count)
	s := tsSession(t, root)
	s.changeDocument("textDocument/didOpen", p)
	checkProjectCallers(t, s, p, count)
	if s.manifest.tsProject != nil || tsProjectBusy.Load() {
		t.Fatal("small query retained whole project")
	}
	v := s.typeView()
	input, _ := v.tsInput(filePath(p.Document.URI), false, p.Document.Text)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	input.ctx = ctx
	if v.buildTSProject(input, "record") != nil || tsProjectBusy.Load() {
		t.Fatal("cancelled query leaked a reservation")
	}
}

func TestTypeScriptReferenceProjectRefreshAndTransientBuffers(t *testing.T) {
	const count = tsProjectMinCallers
	root, p := tsProjectFixture(t, count)
	s := tsSession(t, root)
	s.ctx = t.Context()
	s.changeDocument("textDocument/didOpen", p)
	checkProjectCallers(t, s, p, count)
	project := s.manifest.tsProject
	if project == nil {
		t.Fatal("expected admitted project")
	}
	initial := s.stats().TSProject
	file := fileURI(filepath.Join(root, "caller40.ts"))
	d := document{URI: file, Text: tsServiceUse, Version: 1}
	s.changeDocument("textDocument/didOpen", params{Document: d})
	s.changeDocument("textDocument/didClose", params{Document: d})
	if s.manifest.tsProject != project {
		t.Fatal("discarded current graph after a read-only file visit")
	}
	checkProjectCallers(t, s, p, count)
	if initial.Hits != 0 {
		t.Fatal("status retained mutable state")
	}
	original := project.revision
	d.Text = tsServiceOther
	s.changeDocument("textDocument/didOpen", params{Document: d})
	checkProjectCallers(t, s, p, count, file)
	if s.manifest.tsProject != project || original == project.revision || project.status.Updates != 1 {
		t.Fatal("failed to advance to the new overlay revision")
	}
	checkProjectCallers(t, s, p, count, file)
	s.changeDocument("textDocument/didClose", params{Document: d})
	if s.manifest.tsProject != nil || tsProjectBusy.Load() {
		t.Fatal("discarding a dirty overlay retained a previous user revision")
	}
	checkProjectCallers(t, s, p, count)
}

func TestTypeScriptReferenceProjectOperatorLimit(t *testing.T) {
	old := debug.SetMemoryLimit(96 << 20)
	defer debug.SetMemoryLimit(old)
	root, p := tsProjectFixture(t, tsProjectMinCallers)
	s := tsSession(t, root)
	s.ctx = t.Context()
	s.changeDocument("textDocument/didOpen", p)
	checkProjectCallers(t, s, p, tsProjectMinCallers)
	if s.manifest.tsProject != nil || tsProjectBusy.Load() || debug.SetMemoryLimit(-1) != 96<<20 {
		t.Fatal("tight operator budget was overridden or retained")
	}
}

func TestTypeScriptReferenceProjectDefinitionDemand(t *testing.T) {
	root, _ := tsProjectFixture(t, tsProjectMinCallers)
	doc := document{URI: fileURI(filepath.Join(root, "caller0.ts")), Version: 1, Text: tsServiceUse}
	s := tsSession(t, root)
	s.ctx = t.Context()
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	lookup := func(delta int) {
		t.Helper()
		p := params{Document: doc, Position: syntax.Positions([]byte(doc.Text))(strings.Index(doc.Text, "record") + delta)}
		result, err := s.query(request{Method: "textDocument/definition"}, p)
		got, ok := result.([]protocol.Location)
		if err != nil || !ok || len(got) != 1 || filepath.Base(filePath(got[0].URI)) != "model.ts" || int(got[0].Range.Start.Character) != strings.Index(tsServiceModel, "record") {
			t.Fatalf("unexpected definition: %+v, %+v", result, err)
		}
	}
	lookup(0)
	if s.manifest.tsProject != nil || tsProjectBusy.Load() {
		t.Fatal("one lookup retained a graph")
	}
	v := s.typeView()
	in, _ := v.tsInput(filePath(doc.URI), false, doc.Text)
	for i := range tsFileLimit {
		in.loaded[fmt.Sprintf("unit%d", i)] = ""
	}
	d := &s.manifest.tsDemand
	*d = tsDefinitionDemand{}
	if d.ready(in.config) {
		t.Fatal("new demand should be empty")
	}
	v.recordTSDefinition(in)
	if d.ready(in.config) {
		t.Fatal("one miss admitted a project")
	}
	v.recordTSDefinition(in)
	if d.ready("another project") {
		t.Fatal("demand crossed a project boundary")
	}
	*d = tsDefinitionDemand{config: in.config, since: time.Now().Add(-2 * tsProjectIdle), inputs: 2 * tsFileLimit}
	if d.ready(in.config) {
		t.Fatal("expired lookups contributed to demand")
	}
	v.recordTSDefinition(in)
	v.recordTSDefinition(in)
	lookup(0)
	if s.manifest.tsProject != nil {
		t.Fatal("cached request started a new project")
	}
	lookup(2)
	if p := s.manifest.tsProject; p == nil || p.status.Trigger != "definitions" || p.status.Hits == 0 {
		t.Fatalf("sustained demand did not reuse a new project: %+v", s.stats().TSProject)
	}
	s.close()
	if tsProjectBusy.Load() {
		t.Fatal("session close leaked a project")
	}
}

func TestTypeScriptReferenceProjectExcludesLooseRootAcrossColdAndWarmRequests(t *testing.T) {
	const n = tsProjectMinCallers
	root, _ := tsProjectFixture(t, n)
	write := tsGraphWriter(t, root)
	write("tsconfig.json", `{"exclude":["000-hidden.ts","nested"]}`)
	hidden := write("000-hidden.ts", tsServiceUse)
	s := tsSession(t, root)
	s.ctx = t.Context()
	for _, i := range []int{0, 1, 0} {
		uri := fileURI(filepath.Join(root, fmt.Sprintf("caller%d.ts", i)))
		q := params{Document: document{URI: uri, Text: tsServiceUse, Version: 1}, Position: syntax.Positions([]byte(tsServiceUse))(strings.Index(tsServiceUse, "record"))}
		if _, ok := s.open[uri]; !ok {
			s.changeDocument("textDocument/didOpen", q)
		}
		checkProjectCallers(t, s, q, n)
		p := s.manifest.tsProject
		if p == nil || p.program.HasSource(filepath.ToSlash(filePath(hidden))) {
			t.Fatal("configured roots were not respected")
		}
	}
}

func TestTypeScriptReferenceProjectParentConfig(t *testing.T) {
	root, _ := tsProjectFixture(t, tsProjectMinCallers)
	write := tsGraphWriter(t, root)
	write("tsconfig.shared.json", `{"compilerOptions":{"strict":true}}`)
	write("nested/tsconfig.json", `{"extends":"../tsconfig.shared.json"}`)
	s := tsSession(t, root)
	s.ctx = t.Context()
	file := filepath.Join(root, "nested", "other.ts")
	v := s.typeView()
	in, _ := v.tsInput(file, false, string(v.read(file)))
	if in == nil {
		t.Fatal("no TS input")
	}
	for _, entry := range v.tsProjectInputs(in) {
		if entry.path == filepath.Join(root, "tsconfig.shared.json") {
			return
		}
	}
	t.Fatal("omitted a parent config from the project")
}
