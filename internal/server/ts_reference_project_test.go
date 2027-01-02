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

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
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

func TestTypeScriptReferenceProjectFromAccess(t *testing.T) {
	const callers = tsProjectMinCallers
	root, model := tsProjectFixture(t, callers)
	s := tsSession(t, root)
	s.ctx = t.Context()
	active := filepath.Join(root, "caller0.ts")
	doc := document{URI: fileURI(active), Version: 1, Text: tsServiceUse}
	p := params{Document: doc, Position: syntax.Positions([]byte(doc.Text))(strings.Index(doc.Text, "record") + 2)}
	s.changeDocument("textDocument/didOpen", p)
	check := func(useBag, include bool) {
		t.Helper()
		p.Context.IncludeDeclaration = include
		reply, failure := s.query(request{Method: "textDocument/references"}, p)
		got, ok := reply.([]protocol.Location)
		if !ok || failure != nil {
			t.Fatalf("query failure: %v %T", failure, reply)
		}
		want := map[protocol.Location]bool{}
		add := func(uri, text string, start int) {
			at := syntax.Positions([]byte(text))
			want[protocol.Location{URI: uri, Range: protocol.Range{Start: at(start), End: at(start + len("record"))}}] = true
		}
		def := strings.Index(tsServiceModel, "record")
		if useBag {
			def = strings.LastIndex(tsServiceModel, "record")
			for _, name := range []string{"caller0.ts", "unrelated.ts"} {
				add(fileURI(filepath.Join(root, name)), tsServiceOther, strings.Index(tsServiceOther, "record"))
			}
		} else {
			for i := range callers {
				add(fileURI(filepath.Join(root, fmt.Sprintf("caller%d.ts", i))), tsServiceUse, strings.Index(tsServiceUse, "record"))
			}
		}
		if include {
			add(model.Document.URI, tsServiceModel, def)
		}
		for _, site := range got {
			if !want[site] {
				t.Fatalf("unexpected or repeated reference %+v", site)
			}
			delete(want, site)
		}
		if len(want) != 0 {
			t.Fatalf("omitted %d references (got %d)", len(want), len(got))
		}
	}
	check(false, false)
	if s.manifest.tsProject == nil || s.manifest.tsProject.status.Trigger != "references" {
		t.Fatal("high-fanout access did not reserve a program")
	}
	check(false, true)
	// The same position now names a different class's method. Resolve
	// against the editor text even if the file length is unchanged.
	p.Document.Version++
	p.Document.Text = tsServiceOther
	s.changeDocument("textDocument/didChange", params{Document: p.Document, Changes: []struct {
		Text string `json:"text"`
	}{{Text: tsServiceOther}}})
	check(true, true)
	check(true, false)
}

func TestTypeScriptReferenceProjectAdmissionHints(t *testing.T) {
	root, _ := tsProjectFixture(t, tsProjectMinCallers)
	s := tsSession(t, root)
	s.ctx = t.Context()
	active := filepath.Join(root, "caller0.ts")
	doc := document{URI: fileURI(active), Version: 1, Text: tsServiceUse}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	v := s.typeView()
	in, _ := v.tsInput(active, false, doc.Text)
	admit := func(word string) string {
		query := "item." + word + "()"
		return v.tsAccessAdmission(in, active, query, len(query)-2)
	}
	v.manifest.tsWords = nil
	for _, query := range []string{"// item.record", "\"item.record\"", "broken( item.record()", "const record = 2", "class Box { record() {} }"} {
		if v.tsAccessAdmission(in, active, query, strings.Index(query, "record")+2) != "" {
			t.Fatalf("admitted a non-access in %q", query)
		}
	}
	if admit("record") != "record" || admit("reco") != "" || admit("notHere") != "" {
		t.Fatal("cold sampling did not honor identifier boundaries")
	}
	if v.manifest.tsProject != nil || tsProjectBusy.Load() {
		t.Fatal("a scheduling hint allocated the program")
	}
	// Simulate a stale positive for every file. Full admission must still
	// read the current source and verify the number of matching inputs.
	for path := range v.manifest.files {
		v.manifest.rememberTSWords(path, []byte("notHere"))
	}
	if admit("notHere") != "notHere" || v.buildTSProject(in, "notHere") != nil || tsProjectBusy.Load() {
		t.Fatal("stale hints became evidence of a caller")
	}
	ctx, cancel := context.WithCancel(in.ctx)
	cancel()
	in.ctx = ctx
	if admit("notHere") != "" {
		t.Fatal("canceled work admitted")
	}
	in.ctx = t.Context()
	prev := debug.SetMemoryLimit(96 << 20)
	defer debug.SetMemoryLimit(prev)
	if admit("notHere") != "" {
		t.Fatal("operator memory limit bypassed")
	}
	debug.SetMemoryLimit(prev)
	v.isOpen = func(string) bool { return false }
	if admit("notHere") != "" {
		t.Fatal("unopened buffer admitted")
	}
}

func TestTypeScriptReferenceProjectSampleBudget(t *testing.T) {
	root, _ := tsProjectFixture(t, tsProjectMinCallers)
	s := tsSession(t, root)
	s.ctx = t.Context()
	active := filepath.Join(root, "caller0.ts")
	text := "item.record()" + strings.Repeat(" ", tsFanoutPrefix*2)
	doc := document{URI: fileURI(active), Version: 1, Text: text}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	v := s.typeView()
	in, _ := v.tsInput(active, false, doc.Text)
	var buf [4]byte
	if got := string(v.projectSample(active, buf[:])); got != "item" {
		t.Fatalf("open prefix %q", got)
	}
	if got := string(v.projectSample(filepath.Join(root, "caller1.ts"), buf[:])); got != "impo" {
		t.Fatalf("disk prefix %q", got)
	}
	if got := v.projectSample(filepath.Join(root, "nested", "unknown.ts"), buf[:]); got != nil {
		t.Fatal("unlisted file sampled")
	}
	var total, probes int
	v.projectSample = func(path string, dst []byte) []byte {
		if tsConfig(path) || len(dst) > tsFanoutPrefix {
			t.Fatalf("bad probe %s of %d", path, len(dst))
		}
		total += len(dst)
		probes++
		return dst[:copy(dst, "item.record()")]
	}
	for _, limit := range []int64{tsProjectMemory, tsProjectHeadroom + (8 << 20)} {
		total, probes = 0, 0
		prev := debug.SetMemoryLimit(limit)
		ok := v.tsLikelyFanout(in, "record")
		allowed := tsProjectReadLimit()
		debug.SetMemoryLimit(prev)
		if !ok || probes > tsFanoutSamples || int64(total) > allowed || total > tsFanoutSamples*tsFanoutPrefix {
			t.Fatalf("admission %t, %d probes %d/%d bytes", ok, probes, total, allowed)
		}
	}
}

func TestTypeScriptReferenceProjectDiscardChangedCallerWhileBuilding(t *testing.T) {
	for _, change := range []string{"access", "lateAfterReceiverResolution", "lateEditorSwitch", "lateFailedRead"} {
		t.Run(change, func(t *testing.T) { checkTSChangedCaller(t, change) })
	}
}

func checkTSChangedCaller(t *testing.T, change string) {
	t.Helper()
	const callers = tsProjectMinCallers
	root, _ := tsProjectFixture(t, callers)
	s := tsSession(t, root)
	s.ctx = t.Context()
	active := filepath.Join(root, "caller0.ts")
	doc := document{URI: fileURI(active), Version: 1, Text: tsServiceUse}
	at := syntax.Positions([]byte(doc.Text))(strings.Index(doc.Text, "record") + 1)
	p := params{Document: doc, Position: at}
	s.changeDocument("textDocument/didOpen", p)
	changed := filepath.Join(root, "caller1.ts")
	info, err := os.Stat(changed)
	if err != nil {
		t.Fatal(err)
	}
	v := s.typeView()
	switched := false
	v.betweenBatches = func() {
		if switched || !tsProjectBusy.Load() {
			return
		}
		switched = true
		if err := os.WriteFile(changed, []byte(tsServiceOther), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(changed, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	if change != "access" {
		// Miss the scheduling probe. The ordinary receiver graph now
		// contains caller1.ts before a project is admitted.
		v.manifest.tsWords = nil
		v.projectSample = nil
		switchCaller := v.betweenBatches
		v.betweenBatches = func() {}
		v.waitForTSBuild = func(context.Context, <-chan struct{}) {
			switchCaller()
			if change == "lateEditorSwitch" {
				v.manifest.tsEditor = &tsEditor{}
			}
		}
		if change == "lateFailedRead" {
			// The reader factory runs on the session goroutine. Change a
			// caller after the small graph was checked and fail a different
			// read before the compiler starts. Retry normally on fallback.
			factory := v.projectReader
			v.projectReader = func() tsProjectReader {
				if !tsProjectBusy.Load() {
					return factory()
				}
				switchCaller()
				read := factory()
				return func(input *tsProjectInput, verify bool) []byte {
					if filepath.Base(input.path) == "unrelated.ts" {
						return nil
					}
					return read(input, verify)
				}
			}
		}
	}
	result, ok := v.tsMember(doc.URI, tsbridge.MemberQuery{Method: "textDocument/references", At: tsbridge.Position(at)})
	if !switched {
		t.Fatal("the change did not occur during project admission")
	}
	if !ok || len(result.Sites) != callers-1 {
		t.Fatalf("read across a receiver change, got %d uses, want %d", len(result.Sites), callers-1)
	}
	for _, site := range result.Sites {
		if site.Path == filepath.ToSlash(changed) {
			t.Fatalf("retained previous receiver at %+v", site)
		}
	}
	// The failed admission must not poison the cache or the next lookup.
	checkProjectCallers(t, s, p, callers, fileURI(changed))
}
