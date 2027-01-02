package server

import (
	"bytes"
	"context"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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

// Only the session loop may launch these reads. It joins all workers before
// servicing another message. Workers share neither readers nor scratch bytes.
func (v *typeView) readProject(ctx context.Context, inputs []tsProjectInput, verify bool, use func(int, []byte) bool) bool {
	var wg sync.WaitGroup
	var next atomic.Int64
	var stopped atomic.Bool
	for range min(4, runtime.GOMAXPROCS(0), len(inputs)) {
		read := v.projectReader()
		wg.Go(func() {
			for !stopped.Load() && ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= len(inputs) {
					return
				}
				data := read(&inputs[i], verify)
				if data == nil || !use(i, data) {
					stopped.Store(true)
					return
				}
			}
		})
	}
	wg.Wait()
	return !stopped.Load() && ctx.Err() == nil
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

func (v *typeView) currentTSProject(in *tsInput, revision *tsProjectRevision) *tsReferenceProject {
	p := v.manifest.tsProject
	if p == nil || p.files != in.files || p.config != in.config || v.projectReader == nil || revision != nil && revision != p.revision {
		return nil
	}
	if b := p.pending; b != nil {
		select {
		case <-in.ctx.Done():
			return nil
		case <-b.done:
			p.program, p.pending = b.program, nil
		}
	}
	if !p.program.Usable() || !v.validateTSProject(p, in) {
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
		ready := make(chan *tsbridge.ReferenceProject, 1)
		go func() { ready <- tsbridge.NewReferenceProject(in.ctx, in.config, in.files, files) }()
		v.betweenBatches()
		p.program = <-ready
	}
	if !p.program.Usable() || in.ctx.Err() != nil || v.manifest.tsEditor == nil || v.manifest.tsEditor.files != in.files || !p.matchesRequest(in) {
		return nil
	}
	p.idle = time.NewTimer(tsProjectIdle)
	v.manifest.tsProject = p
	return p
}

func (v *typeView) projectReferences(in *tsInput, target tsbridge.Site, q tsbridge.MemberQuery, word string) ([]tsbridge.Site, *tsProjectRevision) {
	p := v.currentTSProject(in, nil)
	if p == nil {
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
	if !open || sourceLanguage(path) != "typescript" || !s.manifest.known(path) || !s.accepts(path) || !s.inScope(path) {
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
	if !ok || !tsbridge.MemberDeclarationAt(path, doc.Text, offset) {
		return
	}
	word := tsWordAt(doc.Text, offset)
	if word == "" {
		return
	}
	v := s.typeView()
	in, _ := v.tsInput(path, false, doc.Text)
	if in == nil || in.config == "" || in.ctx.Err() != nil {
		return
	}
	v.tsParseCache(path, in)
	v.buildTSProject(in, word)
}
