package server

import (
	"context"
	"crypto/sha256"
	"iter"
	"path/filepath"
	"strconv"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

// typeView is request-local. A snapshot has its own version-checked reader
// and never receives a workspace, classpath, cache or host FS fallback.
type typeView struct {
	betweenBatches func()
	waitForTSBuild func(context.Context, <-chan struct{})
	invalid        bool
	ctx            context.Context
	roots          []string
	manifest       *manifest
	index          *jvm.Index
	syntax         *lexical.Index
	hasConfig      func(string) bool
	isOpen         func(string) bool
	openSources    iter.Seq2[string, string]
	// Script bytes are borrowed until the next input read. The compiler
	// graph owns its string copies before any imports can be resolved.
	read          func(string) []byte
	projectReader func() tsProjectReader
	projectSample func(path string, dst []byte) []byte
	checkDigest   func(string, [sha256.Size]byte) bool
}

func (s *session) sourceDiagnostics(uri string) (protocol.Check, []protocol.Diagnostic, bool) {
	path := filePath(uri)
	if !s.inScope(path) || !s.accepts(path) {
		return protocol.Check{}, nil, false
	}
	v := s.typeView()
	return v.diagnostics(uri)
}

func (s *session) typeView() typeView {
	v := typeView{
		betweenBatches: s.betweenBatches, waitForTSBuild: s.waitForTSBuild,
		ctx: s.ctx, roots: s.roots, manifest: s.manifest, index: s.index, syntax: s.syntax,
	}
	scratch := candidateReader()
	v.checkDigest = s.checkScriptInput(scratch)
	v.isOpen = func(path string) bool { _, ok := s.open[fileURI(path)]; return ok }
	v.openSources = func(yield func(string, string) bool) {
		for uri, doc := range s.open {
			if !yield(filePath(uri), doc.Text) {
				return
			}
		}
	}
	v.hasConfig = func(p string) bool {
		_, disk := s.seen[fileURI(p)]
		_, open := s.open[fileURI(p)]
		return disk || open
	}
	v.projectReader = s.newTSProjectReader
	v.projectSample = s.sampleTSInput
	v.read = s.scriptReader(scratch)
	return v
}

// The session loop can distribute independent reads while it is paused.
// Each reader owns a separate scratch buffer. No session changes, index
// writes or interleaved requests are permitted until the readers join.
func (s *session) scriptReader(scratch func(string) ([]byte, error)) func(string) []byte {
	return func(p string) []byte {
		name := fileURI(p)
		if tsConfig(p) {
			if d, ok := s.open[name]; ok {
				return []byte(d.Text)
			}
			if b, err := readInput(p); err == nil && s.seen[name] == fileKey(p, b) {
				return b
			}
			return nil
		}
		// Checking a common member can scan thousands of files. Only
		// the selected roots need their contents after the next read.
		read := readInput
		if lang := sourceLanguage(p); lang == "javascript" || lang == "typescript" {
			read = scratch
		}
		data, _ := s.syntaxSource(p, name, read)
		return data
	}
}

func (s *typeView) diagnostics(uri string) (protocol.Check, []protocol.Diagnostic, bool) {
	path := filePath(uri)
	if !s.manifest.known(path) || s.manifest.files[path] == protocol.Failed {
		return protocol.Check{}, nil, false
	}
	lang := sourceLanguage(path)
	switch lang {
	case "zig":
		if s.syntax.Partial(uri) {
			return protocol.Check{}, nil, false
		}
		return protocol.Check{State: "incomplete", Engine: "one-lsp-zig", Reason: "zigScalarLiterals"}, s.syntax.ZigProblems(s.ctx, uri), true
	case "dart":
		if s.syntax.Partial(uri) {
			return protocol.Check{}, nil, false
		}
		return protocol.Check{State: "incomplete", Engine: "one-lsp-dart", Reason: "dartScalarTypes"}, s.syntax.DartTypeProblems(s.ctx, uri), true
	case "php":
		if s.syntax.Partial(uri) {
			return protocol.Check{}, nil, false
		}
		return protocol.Check{State: "incomplete", Engine: "one-lsp-php", Reason: "phpStrictLiteralArguments"}, s.syntax.PHPTypeProblems(s.ctx, uri), true
	case "csharp":
		if s.syntax.Partial(uri) {
			return protocol.Check{}, nil, false
		}
		return protocol.Check{State: "incomplete", Engine: "one-lsp-csharp", Reason: "csharpLiteralArguments"}, s.syntax.CSharpTypeProblems(s.ctx, uri), true
	case "python":
		if s.syntax.Partial(uri) {
			return protocol.Check{}, nil, false
		}
		return protocol.Check{State: "incomplete", Engine: "one-lsp-python", Reason: "pythonAnnotatedTypes"}, s.syntax.PythonProblems(s.ctx, uri), true
	case "c", "cpp":
		data := s.read(path)
		if data == nil {
			return protocol.Check{State: "incomplete", Reason: "readFailed"}, s.syntax.Problems(uri), true
		}
		// A recovery elsewhere in a translation unit does not invalidate
		// intact calls. Keep syntax warnings, including after an edit is undone.
		items := s.syntax.NativeTypeProblems(s.ctx, uri, data, s.read)
		if s.syntax.Partial(uri) && len(items) == 0 {
			return protocol.Check{State: "syntaxOnly"}, s.syntax.Problems(uri), true
		}
		return protocol.Check{State: "incomplete", Engine: "one-lsp-cpp", Reason: "nativeLiteralArguments"}, append(items, s.syntax.Problems(uri)...), true
	case "java", "kotlin", "scala", "groovy":
		if protocol.GradleScript(path) || s.index.Partial(uri) {
			return protocol.Check{}, nil, false
		}
		data := s.read(path)
		if data == nil {
			return protocol.Check{State: "incomplete", Reason: "readFailed"}, nil, true
		}
		return protocol.Check{State: "incomplete", Engine: "one-lsp-jvm", Reason: "jvmScalarTypes"}, s.index.TypeProblems(s.ctx, uri, data), true
	case "typescript", "javascript":
		items := s.syntax.Problems(uri)
		if len(items) > 0 {
			return protocol.Check{State: "syntaxOnly"}, items, true
		}
		check, items := s.tsDiagnostics(path, lang == "javascript")
		return check, items, true
	}
	return protocol.Check{}, nil, false
}

const tsFileLimit = 256
const tsInputLimit = 16 << 20

type tsInput struct {
	ctx         context.Context
	config      string
	files       *tsbridge.FileSet
	root        string
	loaded      map[string]string
	configs     []string
	read        func(string) (string, bool)
	large       bool
	limited     bool
	unavailable bool
	// A skipped input could fit the byte budget after an edit. Its bytes
	// did not enter the graph so the cache cannot revalidate it.
	oversized bool
	// A project changed while a compiler was running. Do not mix the
	// original caller graph with bytes read after that build.
	staleProject bool
}

// Config names are resolution candidates, not source files. Keep them out
// of index coverage and invalidate cached file sets when membership changes.
// Changes to existing files are validated through the normal version reader.
func (m *manifest) setTSConfig(path string, present bool) {
	if m == nil || m.tsConfigNames[path] == present {
		return
	}
	if present {
		if m.tsConfigNames == nil {
			m.tsConfigNames = make(map[string]bool)
		}
		m.tsConfigNames[path] = true
	} else {
		delete(m.tsConfigNames, path)
	}
	m.tsReferences = nil
	m.closeTSEditor(path)
}

func (s *typeView) tsConfigs(root, path string, js bool) []string {
	var configs []string
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		for _, base := range []string{"tsconfig.json", "jsconfig.json"} {
			if !js && base == "jsconfig.json" {
				continue
			}
			p := filepath.Join(dir, base)
			if s.hasConfig(p) {
				name := filepath.ToSlash(p)
				configs = append(configs, name)
			}
		}
		if dir == root || filepath.Dir(dir) == dir {
			break
		}
	}
	return configs
}

func (s *typeView) tsFiles(root string, configs []string) *tsbridge.FileSet {
	if e := s.manifest.tsEditor; e.matches(root, s.roots, configs) {
		return e.files
	}
	files := map[string]string{}
	for p := range s.manifest.files {
		if lang := sourceLanguage(p); lang != "typescript" && lang != "javascript" {
			continue
		}
		if len(s.roots) > 1 && containingRoot(s.roots, p) != root {
			continue
		}
		if rel, err := filepath.Rel(root, p); err != nil || !filepath.IsLocal(rel) {
			continue
		}
		files[filepath.ToSlash(p)] = ""
		if len(files) > 50000 {
			return nil
		}
	}
	if len(configs) != 0 {
		// Let the compiler resolve extends (including JSONC and arrays).
		// Only names are exposed here. Content uses the same per-request
		// budget and version checks as the entry config and imports.
		for p := range s.manifest.tsConfigNames {
			if containingRoot(s.roots, p) == root {
				files[filepath.ToSlash(p)] = ""
				if len(files) > 50000 {
					return nil
				}
			}
		}
		for _, name := range configs {
			files[name] = ""
		}
	}
	return tsbridge.NewFileSet(files)
}

// Resolve only submitted file names in the same workspace root. Compiler IO is
// scoped to the request and never consults npm, a global tsserver or plugins.
func (s *typeView) tsInput(path string, js bool, active string) (*tsInput, string) {
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	root := containingRoot(s.roots, path)
	if root == "" {
		return nil, "noWorkspace"
	}
	configs := s.tsConfigs(root, path, js)
	files := s.tsFiles(root, configs)
	if files == nil {
		return nil, "typescriptManifestLimit"
	}
	config := ""
	if len(configs) > 0 {
		config = configs[0]
	}
	in := &tsInput{ctx: ctx, root: root, config: config, files: files, configs: configs}
	return s.tsGraph(in, filepath.ToSlash(path), active)
}

// Each compiler graph shares the request's immutable manifest and reader,
// but charges its own file and byte budget.
func (s *typeView) tsGraph(project *tsInput, name, active string) (*tsInput, string) {
	return s.tsBoundedGraph(project, name, active, tsFileLimit, tsInputLimit)
}

func (s *typeView) tsBoundedGraph(project *tsInput, name, active string, fileLimit, remaining int) (*tsInput, string) {
	ctx, files := project.ctx, project.files
	loaded := map[string]string{}
	if active != "" {
		if len(active) > remaining {
			return nil, "typescriptInputIncomplete"
		}
		loaded[name] = active
		remaining -= len(active)
	}
	in := &tsInput{ctx: ctx, root: project.root, config: project.config, files: files, loaded: loaded, configs: project.configs}
	in.read = func(name string) (string, bool) {
		if t, ok := loaded[name]; ok {
			return t, true
		}
		if !files.Contains(name) || ctx.Err() != nil {
			return "", false
		}
		if len(loaded) >= fileLimit || remaining <= 0 {
			in.unavailable = in.unavailable || tsConfig(name)
			in.limited = true
			return "", false
		}
		data := s.read(filepath.FromSlash(name))
		if data == nil || len(data) > remaining {
			in.oversized = true
			in.unavailable = in.unavailable || data == nil || tsConfig(name)
			in.limited = true
			return "", false
		}
		remaining -= len(data)
		loaded[name] = string(data)
		return loaded[name], true
	}
	return in, ""
}

func (s *typeView) tsDiagnostics(path string, js bool) (protocol.Check, []protocol.Diagnostic) {
	check := protocol.Check{State: "incomplete", Engine: "typescript-go", Reason: "typescriptDocumentGraph"}
	in, reason := s.tsInput(path, js, "")
	if in == nil {
		check.Reason = reason
		return check, nil
	}
	name := filepath.ToSlash(path)
	text, ok := in.read(name)
	if !ok {
		check.Reason = "readFailed"
		return check, nil
	}
	diags, reason := tsbridge.Check(in.ctx, name, in.config, js, in.files, in.read)
	if reason != "" {
		check.Reason = reason
	}
	if in.limited {
		check.Reason = "typescriptInputIncomplete"
	}
	if len(diags) == 0 {
		return check, nil
	}
	pos := syntax.Positions([]byte(text))
	var items []protocol.Diagnostic
	for _, d := range diags {
		if d.Start < 0 || d.Start > d.End || d.End > len(text) {
			continue
		}
		items = append(items, protocol.Diagnostic{Range: protocol.Range{Start: pos(d.Start), End: pos(d.End)}, Code: "TS" + strconv.Itoa(int(d.Code)), Source: check.Engine, Severity: 1, Message: d.Message})
	}
	return check, items
}

// Snapshot reads must go through the original root and blob checks, never
// through a workspace reader, even for compiler-discovered dependencies.
func (s *snapshot) sourceDiagnostics(ctx context.Context, uri string) (protocol.Check, []protocol.Diagnostic, bool, *rpcError) {
	v := s.typeView(ctx)
	check, items, ok := v.diagnostics(uri)
	if v.invalid && s.blobs != nil {
		return protocol.Check{}, nil, false, versionUnavailable()
	}
	return check, items, ok, nil
}

func (s *snapshot) typeView(ctx context.Context) *typeView {
	v := &typeView{ctx: ctx, roots: []string{s.root}, manifest: s.manifest, index: s.jvm, syntax: s.syntax}
	relative := func(p string) string {
		name, err := filepath.Rel(s.root, p)
		if err != nil || !filepath.IsLocal(name) {
			return ""
		}
		return filepath.ToSlash(name)
	}
	v.isOpen = func(path string) bool { _, ok := s.open[relative(path)]; return ok }
	v.openSources = func(yield func(string, string) bool) {
		for rel, text := range s.typeOverlays {
			if !yield(filepath.Join(s.root, filepath.FromSlash(rel)), text) {
				return
			}
		}
	}
	v.hasConfig = func(p string) bool {
		name := relative(p)
		_, open := s.typeOverlays[name]
		return s.disk[name] || open
	}
	v.read = func(p string) []byte {
		name := relative(p)
		if text, ok := s.typeOverlays[name]; ok {
			return []byte(text)
		}
		if !s.disk[name] {
			return nil
		}
		b, err := s.readBytes(name)
		if err != nil {
			v.invalid = true
			return nil
		}
		return b
	}
	return v
}
