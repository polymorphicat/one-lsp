package server

import (
	"bytes"
	"cmp"
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Use the larger compiler for high fanout or sustained definition demand.
// Keep the ordinary path for snapshots, edits, small lookups and
// sessions unable to reserve the process-wide slot. No source crosses it.
const (
	tsProjectMinCallers = 2 * tsFileLimit
	tsProjectMaxFiles   = 5120
	tsProjectMaxBytes   = 64 << 20
	tsProjectProbeMax   = 1 << 20
)

type tsProjectStatus struct {
	Building    bool   `json:"building,omitempty"`
	Trigger     string `json:"trigger"`
	Inputs      int    `json:"inputs"`
	SourceBytes int    `json:"sourceBytes"`
	Hits        int    `json:"hits"`
	Updates     int    `json:"updates"`
	GoLimit     int64  `json:"goSoftLimitBytes"`
	IdleSeconds int    `json:"idleSeconds"`
}

// Cache entries retain only an identity token, never the compiler or inputs.
type tsProjectRevision struct{ _ byte }

type tsProjectInput struct {
	name string
	path string
	uri  string
	text string
	key  indexcache.Key
}

type tsReferenceProject struct {
	program  *tsbridge.ReferenceProject
	pending  *tsProjectBuild
	revision *tsProjectRevision
	files    *tsbridge.FileSet
	inputs   []tsProjectInput
	config   string
	status   tsProjectStatus
	idle     *time.Timer
	budget   tsProjectBudget
}

func (m *manifest) releaseTSProject() {
	if m == nil || m.tsProject == nil {
		return
	}
	p := m.tsProject
	m.tsProject = nil
	p.idle.Stop()
	if p.pending != nil {
		p.pending.stop()
		<-p.pending.done
		p.pending = nil
	}
	p.program, p.inputs, p.files = nil, nil, nil
	p.budget.release(p.status.SourceBytes >= 4<<20)
}

// A temporary open/close pair from a read-only client is common. Keep the
// project only when the editor, compiler and restored disk bytes all agree.
// Neither a close nor a status poll extends the idle period.
func (m *manifest) closeTSBuffer(name, text string, disk []byte) {
	if m != nil && m.tsProject != nil && !tsConfig(name) && disk != nil &&
		text == string(disk) && m.tsProject.matchesBuffer(filepath.ToSlash(name), text) {
		m.lastTS = nil
		return
	}
	m.closeTSEditor(name)
}

func (m *manifest) tsProjectExpiry() <-chan time.Time {
	if m == nil || m.tsProject == nil {
		return nil
	}
	return m.tsProject.idle.C
}

// The file set and session scope are immutable for a live program. For a
// new input use the ordinary scoped reader. On reuse, compare the submitted
// text and the exact on-disk bytes, even for unwatched and same-size edits.
// A read-only revision never supplies this factory.
type tsProjectReader func(*tsProjectInput, bool) []byte

func (s *session) newTSProjectReader() tsProjectReader {
	scratch := candidateReader()
	first := s.scriptReader(scratch)
	return func(input *tsProjectInput, verify bool) []byte {
		if !verify {
			return first(input.path)
		}
		if doc, open := s.open[input.uri]; open {
			return []byte(doc.Text)
		}
		if key, indexed := s.seen[input.uri]; (indexed || tsConfig(input.path)) && input.key != key {
			return nil
		}
		data, err := scratch(input.path)
		if err != nil {
			return nil
		}
		return data
	}
}

func (v *typeView) readProject(ctx context.Context, inputs []tsProjectInput, verify bool, use func(int, []byte) bool) bool {
	var group tsReadGroup
	return group.run(ctx, len(inputs), v.projectReader, func(i int, read tsProjectReader) bool {
		data := read(&inputs[i], verify)
		return data != nil && use(i, data)
	})
}

func (p *tsReferenceProject) matchesRequest(in *tsInput) bool {
	for name, text := range in.loaded {
		if !p.program.Matches(name, text) {
			return false
		}
	}
	return true
}

// Check every input, including omitted and previously unindexed callers.
// A single open overlay may be refreshed incrementally. Never patch a
// configuration change, a disk mismatch, or a multi-file transition.
func (v *typeView) validateTSProject(p *tsReferenceProject, in *tsInput) bool {
	var changed atomic.Pointer[tsProjectInput]
	if !v.readProject(in.ctx, p.inputs, true, func(i int, data []byte) bool {
		input := &p.inputs[i]
		if input.text == string(data) {
			return true
		}
		if tsConfig(input.path) || v.isOpen == nil || !v.isOpen(input.path) {
			return false
		}
		next := *input
		next.text = string(data)
		next.key = fileKey(input.path, data)
		return changed.CompareAndSwap(nil, &next)
	}) {
		return false
	}
	if next := changed.Load(); next != nil {
		for i := range p.inputs {
			if p.inputs[i].name != next.name {
				continue
			}
			size := p.status.SourceBytes + len(next.text) - len(p.inputs[i].text)
			if !p.budget.allowsUpdate(p.status.SourceBytes, size) || !p.program.Update(in.ctx, next.name, next.text) {
				return false
			}
			p.inputs[i] = *next
			p.status.SourceBytes = size
			p.status.Updates++
			p.revision = &tsProjectRevision{}
			break
		}
	}
	return p.matchesRequest(in)
}

// A build can be discarded before validation if a nested definition
// switches the editor or the checker gives up. The bounded caller graph
// still predates that wait. Reuse it only if its own inputs are unchanged.
func (v *typeView) recheckTSPrimary(in *tsInput) {
	for name, text := range in.loaded {
		if in.ctx.Err() != nil || in.staleProject {
			return
		}
		if v.read == nil {
			in.staleProject = true
			return
		}
		data := v.read(filepath.FromSlash(name))
		if data == nil || string(data) != text {
			in.staleProject = true
			return
		}
	}
}

func (v *typeView) currentTSProject(in *tsInput, revision *tsProjectRevision) *tsReferenceProject {
	p := v.manifest.tsProject
	if p == nil || p.files != in.files || p.config != in.config || v.projectReader == nil || revision != nil && revision != p.revision {
		return nil
	}
	if b := p.pending; b != nil {
		if v.waitForTSBuild != nil {
			v.waitForTSBuild(in.ctx, b.done)
			// An interleaved definition can select a different editor.
			if v.manifest.tsProject != p || in.ctx.Err() != nil {
				v.recheckTSPrimary(in)
				return nil
			}
		}
		select {
		case <-in.ctx.Done():
			return nil
		case <-b.done:
			p.program, p.pending = b.program, nil
		}
	}
	if !p.program.Usable() || !v.validateTSProject(p, in) {
		v.recheckTSPrimary(in)
		v.manifest.releaseTSProject()
		return nil
	}
	if revision != nil && revision != p.revision {
		return nil
	}
	p.idle.Reset(tsProjectIdle)
	p.status.Hits++
	return p
}

func (v *typeView) tsProjectInputs(in *tsInput) []tsProjectInput {
	var inputs []tsProjectInput
	dir := strings.TrimSuffix(path.Dir(in.config), "/") + "/"
	type folder struct {
		dir string
		js  bool
	}
	seen := map[folder]bool{}
	for name := range in.files.Paths() {
		if in.ctx.Err() != nil {
			return nil
		}
		p := filepath.FromSlash(name)
		if tsConfig(name) {
			// An extends chain may include a config above the entry folder.
			base := strings.TrimSuffix(path.Dir(name), "/") + "/"
			if !strings.HasPrefix(name, dir) && !strings.HasPrefix(in.config, base) {
				continue
			}
		} else {
			key := folder{path.Dir(name), sourceLanguage(p) == "javascript"}
			same, known := seen[key]
			if !known {
				same = v.sameTSProject(in, name)
				seen[key] = same
			}
			if !same {
				continue
			}
		}
		if len(inputs) >= tsProjectMaxFiles {
			return nil
		}
		inputs = append(inputs, tsProjectInput{name: name, path: p})
	}
	return inputs
}

func (v *typeView) buildTSProject(in *tsInput, word string) *tsReferenceProject {
	p := v.compileTSProject(in, word)
	if p == nil {
		return nil
	}
	// Construction may last several seconds, including time spent
	// answering queued reads. Check disk and overlays on first use.
	if !v.validateTSProject(p, in) {
		v.manifest.releaseTSProject()
		in.staleProject = true
		return nil
	}
	return p
}

// Prewarming callers ignore the result. Their first currentTSProject
// acquisition already validates all inputs before use.
func (v *typeView) compileTSProject(in *tsInput, word string) *tsReferenceProject {
	if in.config == "" || v.projectReader == nil || v.manifest.tsEditor == nil || v.manifest.tsEditor.files != in.files ||
		!tsProjectBusy.CompareAndSwap(false, true) {
		return nil
	}
	p := &tsReferenceProject{config: in.config, files: in.files, revision: &tsProjectRevision{}}
	defer func() {
		if v.manifest.tsProject != p {
			p.budget.release(p.status.SourceBytes >= 4<<20)
		}
	}()
	readLimit := tsProjectReadLimit()
	if readLimit == 0 {
		return nil
	}
	p.inputs = v.tsProjectInputs(in)
	if len(p.inputs) < tsProjectMinCallers {
		return nil
	}

	var size, matches atomic.Int64
	needle := []byte(word)
	if !v.readProject(in.ctx, p.inputs, false, func(i int, data []byte) bool {
		if size.Add(int64(len(data))) > readLimit {
			return false
		}
		if word != "" && containsScriptName(data, needle, bytes.Index) {
			matches.Add(1)
		}
		input := &p.inputs[i]
		input.text = string(data)
		input.key = fileKey(input.path, data)
		input.uri = fileURI(input.path)
		return true
	}) || (word != "" && matches.Load() < tsProjectMinCallers) || !p.budget.admit(int(size.Load())) {
		// Even a rejected scan can outlive the caller bytes captured by
		// the first checker. Invalidate that answer before falling back.
		if word != "" {
			v.recheckTSPrimary(in)
		}
		return nil
	}
	files := make(map[string]string, len(p.inputs))
	for _, input := range p.inputs {
		files[input.name] = input.text
	}
	trigger := "references"
	if word == "" {
		trigger = "definitions"
	}
	p.status = tsProjectStatus{Trigger: trigger, Inputs: len(p.inputs), SourceBytes: int(size.Load()), GoLimit: p.budget.limit, IdleSeconds: int(tsProjectIdle / time.Second)}
	if word == "" && v.betweenBatches != nil {
		// Sustained navigation is a hint, not a reason to block a definition
		// on every file. Do not publish this graph until all inputs have
		// been checked again in currentTSProject.
		if in.ctx.Err() == nil {
			p.idle = time.NewTimer(tsProjectIdle)
			p.pending = startTSBuild(in.config, in.files, files)
			v.manifest.tsProject = p
		}
		return nil
	}
	if v.betweenBatches == nil {
		p.program = tsbridge.NewReferenceProject(in.ctx, in.config, in.files, files)
	} else {
		// From here only the compiler owns the immutable copy. While the
		// independent parser workers run, let queued definitions proceed on
		// the session loop. No reader or compiler program crosses sessions.
		ctx, config, paths := in.ctx, in.config, in.files
		v.joinTSBuild(ctx, func() {
			p.program = tsbridge.NewReferenceProject(ctx, config, paths, files)
		})
	}
	if !p.program.Usable() || in.ctx.Err() != nil || v.manifest.tsEditor == nil || v.manifest.tsEditor.files != in.files {
		v.recheckTSPrimary(in)
		return nil
	}
	p.idle = time.NewTimer(tsProjectIdle)
	v.manifest.tsProject = p
	return p
}

func (v *typeView) projectReferences(in *tsInput, target tsbridge.Site, q tsbridge.MemberQuery, word string) ([]tsbridge.Site, *tsProjectRevision) {
	p := v.currentTSProject(in, nil)
	if p == nil && !in.staleProject {
		p = v.buildTSProject(in, word)
	}
	if p == nil {
		return nil, nil
	}
	part, ok := p.program.Navigation(in.ctx, target.Path, q)
	if !ok || part.ReferenceTarget != target || in.ctx.Err() != nil {
		if !p.program.Usable() || in.ctx.Err() != nil {
			v.manifest.releaseTSProject()
		}
		return nil, nil
	}
	p.idle.Reset(tsProjectIdle)
	return part.Sites, p.revision
}

// A previous scan supplies a cheap upper bound on candidate callers. If
// hints are cold, sample a fixed number of files across this configuration.
// This decision only schedules the full check. No samples or hint entries
// are accepted as declarations, references or proof of source freshness.
func (v *typeView) tsAccessAdmission(in *tsInput, path, text string, offset int) string {
	m := v.manifest
	if v.projectReader == nil || v.isOpen == nil || in.config == "" || len(m.files) < tsProjectMinCallers ||
		in.ctx.Err() != nil || tsProjectBusy.Load() || !v.isOpen(path) || tsProjectReadLimit() == 0 {
		return ""
	}
	word := tsWordAt(text, offset)
	if word == "" || len(word) > 128 || len(text) > tsProjectProbeMax {
		return ""
	}
	if len(m.tsWords) >= tsProjectMinCallers {
		if m.scriptSearchCost(word) < tsProjectMinCallers {
			return ""
		}
	} else if !v.tsLikelyFanout(in, word) {
		return ""
	}
	if in.ctx.Err() != nil || !tsbridge.MemberAccessAt(path, text, offset) {
		return ""
	}
	v.tsParseCache(path, in)
	return word
}

// Prefixes are only a scheduling signal. They never enter the input cache,
// participate in exclusion, or stand in for a complete validated read.
func (s *session) sampleTSInput(path string, dst []byte) []byte {
	if _, ok := s.inputGrammar(path); !ok {
		return nil
	}
	if doc, ok := s.open[fileURI(path)]; ok {
		return dst[:copy(dst, doc.Text)]
	}
	if _, err := inputSize(path); err != nil {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	n, err := f.Read(dst)
	if err != nil {
		return nil
	}
	return dst[:n]
}

const (
	tsFanoutSamples = 48
	tsFanoutPrefix  = 32 << 10
)

func (v *typeView) tsLikelyFanout(in *tsInput, word string) bool {
	size := min(tsFanoutPrefix, int(tsProjectReadLimit()/tsFanoutSamples))
	if v.projectSample == nil || size == 0 {
		return false
	}
	inputs := slices.DeleteFunc(v.tsProjectInputs(in), func(src tsProjectInput) bool { return tsConfig(src.name) })
	if len(inputs) < tsProjectMinCallers {
		return false
	}
	slices.SortFunc(inputs, func(a, b tsProjectInput) int { return cmp.Compare(a.name, b.name) })
	buf := make([]byte, size)
	needle := []byte(word)
	needed := (tsProjectMinCallers*tsFanoutSamples + len(inputs) - 1) / len(inputs)
	for i := range tsFanoutSamples {
		if in.ctx.Err() != nil || needed > tsFanoutSamples-i {
			return false
		}
		path := inputs[i*len(inputs)/tsFanoutSamples].path
		if containsScriptName(v.projectSample(path, buf), needle, bytes.Index) {
			needed--
			if needed == 0 {
				return true
			}
		}
	}
	return false
}

// Existing programs also know the active caller. Use its actual receiver,
// keeping the bounded path for unresolved, contextual or unrelated queries.
func (v *typeView) hotTSNavigation(in *tsInput, name string, q tsbridge.MemberQuery) (tsbridge.MemberResult, bool) {
	if q.JavaScript || q.Method != "textDocument/definition" && q.Method != "textDocument/references" {
		return tsbridge.MemberResult{}, false
	}
	if q.Method == "textDocument/definition" && v.manifest.tsProject.building() {
		return tsbridge.MemberResult{}, false
	}
	p := v.currentTSProject(in, nil)
	if p == nil {
		return tsbridge.MemberResult{}, false
	}
	return v.navigateTSProject(p, in, name, q)
}

func (v *typeView) navigateTSProject(p *tsReferenceProject, in *tsInput, name string, q tsbridge.MemberQuery) (tsbridge.MemberResult, bool) {
	result, ok := p.program.Navigation(in.ctx, name, q)
	if !ok || in.ctx.Err() != nil {
		if !p.program.Usable() || in.ctx.Err() != nil {
			v.manifest.releaseTSProject()
		}
		return tsbridge.MemberResult{}, false
	}
	p.idle.Reset(tsProjectIdle)
	if q.Method == "textDocument/definition" {
		return result, len(result.Sites) == 1
	}
	if result.ReferenceTarget.Path == "" || result.OmitDeclaration.Path != "" || result.KeepReceiver {
		return tsbridge.MemberResult{}, false
	}
	result.Sites = mergeTSSites(result.Sites)
	entry := newTSReferenceCache(result.ReferenceTarget, in.config, name, q)
	if entry.save(result.Sites, tsbridge.MemberResult{}) && entry.remember(in) {
		entry.project = p.revision
		entry.cursorOnly = true
		v.manifest.storeTSReferences(entry)
	}
	return result, true
}

// A query at a declared method needs callers, not a second copy of the
// method's own imports. Begin the bounded project while servicing short
// reads. Open, edit and completion do not start a project.
func (s *session) startTSReferenceSearch(uri string, at protocol.Position) {
	if s.manifest == nil || s.manifest.tsProject != nil || tsProjectBusy.Load() || len(s.manifest.files) < tsProjectMinCallers || len(s.manifest.tsConfigNames) == 0 {
		return
	}
	doc, open := s.open[uri]
	path := filePath(uri)
	if !open || len(doc.Text) > tsProjectProbeMax || tsProjectReadLimit() == 0 || sourceLanguage(path) != "typescript" || !s.manifest.known(path) || !s.accepts(path) || !s.inScope(path) {
		return
	}
	// A bounded answer at this cursor may avoid a full project scan. Skip
	// only speculative work. The provider checks the inputs and declaration
	// flag before reuse and can still build a project on a miss.
	name := filepath.ToSlash(path)
	for c := s.manifest.tsReferences; c != nil; c = c.older {
		if c.project == nil && c.active == name && c.at == tsbridge.Position(at) {
			return
		}
	}
	offset, ok := protocol.Offset(doc.Text, at)
	if !ok {
		return
	}
	word := tsWordAt(doc.Text, offset)
	if word == "" || len(word) > 128 || len(s.manifest.tsWords) >= tsProjectMinCallers && s.manifest.scriptSearchCost(word) < tsProjectMinCallers {
		return
	}
	left := strings.TrimRightFunc(doc.Text[:offset], tsIdentifierPart)
	if strings.HasSuffix(strings.TrimRightFunc(left, unicode.IsSpace), ".") || s.ctx != nil && s.ctx.Err() != nil || !tsbridge.MemberDeclarationAt(path, doc.Text, offset) {
		return
	}
	v := s.typeView()
	in, _ := v.tsInput(path, false, doc.Text)
	if in == nil || in.config == "" || in.ctx.Err() != nil {
		return
	}
	v.tsParseCache(path, in)
	v.compileTSProject(in, word)
}
