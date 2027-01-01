// Package rust owns one embedded rust-analyzer database per active Rust
// workspace session. No host command or Cargo plugin participates in a query.
package rust

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

type source struct {
	Path    string `json:"path"`
	URI     string `json:"uri"`
	Text    string `json:"text"`
	SDKPath string `json:"sdk_path,omitempty"`
}
type crate struct {
	buildPath string
	Build     *buildOutput      `json:"build,omitempty"`
	Dir       string            `json:"-"`
	ProcMacro bool              `json:"proc_macro"`
	Features  []string          `json:"features,omitempty"`
	Name      string            `json:"name"`
	Root      string            `json:"root"`
	Edition   string            `json:"edition"`
	Kind      string            `json:"kind"`
	SDK       bool              `json:"sdk"`
	Deps      map[string]string `json:"deps"`
}
type project struct {
	Files  []source `json:"files"`
	Crates []crate  `json:"crates"`
}
type Engine struct {
	graphInputs   map[string]bool
	pendingClose  <-chan time.Time
	missingInputs bool
	compiler      *compilerProject
	db            database
	files         map[string]string
	sizes         map[string]int
	versions      map[string][sha256.Size]byte
	changed       map[string]string
	reason        string
	bytes         int
}
type Status struct {
	BorrowCheck string `json:"borrowCheck,omitempty"`
	Engine      string `json:"engine"`
	Files       int    `json:"files"`
	SourceBytes int    `json:"sourceBytes"`
	Limitation  string `json:"limitation,omitempty"`
}

func (e *Engine) Status() *Status {
	if !e.db.active() || e.pendingClose != nil {
		return nil
	}
	status := &Status{Engine: "rust-analyzer", Files: len(e.files), SourceBytes: e.bytes, Limitation: e.reason, BorrowCheck: "unavailable"}
	if e.compiler != nil {
		status.BorrowCheck = e.compiler.lastState
		if status.BorrowCheck == "" {
			status.BorrowCheck = "pending"
		}
	}
	return status
}
func (e *Engine) Close()                    { e.db.close(); *e = Engine{} }
func (e *Engine) Contains(path string) bool { return e.pendingClose == nil && e.files[path] != "" }

// Some clients open and close an unchanged document for every navigation.
// Detach the database for a short handoff between buffers. The session loop
// owns both expiry and reactivation, so it cannot close a live native query.
func (e *Engine) Suspend(path string, data []byte, grace time.Duration) bool {
	if e.missingInputs || !e.Contains(path) || len(e.changed) != 0 || !e.MatchesDisk(path, data) {
		return false
	}
	e.pendingClose = time.After(grace)
	return true
}

func (e *Engine) PendingClose() <-chan time.Time { return e.pendingClose }

// Resume only if all workspace inputs, including manifests and lockfiles,
// still match the graph. A file watcher may not be installed by this client.
func (e *Engine) Resume(path string, read func(string) ([]byte, error)) {
	if e.pendingClose == nil {
		return
	}
	select {
	case <-e.pendingClose:
		e.Close()
		return
	default:
	}
	e.pendingClose = nil
	if !e.Contains(path) {
		e.Close()
		return
	}
	for name, version := range e.versions {
		data, err := read(name)
		if err != nil || version != sha256.Sum256(data) {
			e.Close()
			return
		}
	}
}

// MatchesDisk checks closed source files read directly by the analysis host.
// Open overlays use Change instead.
func (e *Engine) MatchesDisk(path string, data []byte) bool {
	digest, tracked := e.versions[path]
	return !tracked || digest == sha256.Sum256(data)
}

func (e *Engine) Change(path, text string) {
	if !e.db.active() {
		return
	}
	if !e.Contains(path) || len(text) > 8<<20 || e.bytes-e.sizes[path]+len(text) > maxSourceBytes {
		e.Close()
		return
	}
	// Opening an unchanged file must not evict a warm project. This includes
	// macro entry points and build scripts that normally invalidate the graph.
	version := sha256.Sum256([]byte(text))
	if current, ok := e.versions[path]; ok && current == version {
		return
	}
	if e.graphInputs[e.files[path]] {
		e.Close()
		return
	}
	e.versions[path] = version
	e.bytes += len(text) - e.sizes[path]
	e.sizes[path] = len(text)
	if e.changed == nil {
		e.changed = make(map[string]string)
	}
	e.changed[e.files[path]] = text
	e.compiler.update(e.files[path], text)
}

type Request struct {
	Method             string            `json:"method"`
	Position           protocol.Position `json:"position"`
	Range              *protocol.Range   `json:"range,omitempty"`
	NewName            string            `json:"new_name,omitempty"`
	IncludeDeclaration bool              `json:"include_declaration"`
}

func (e *Engine) Query(path string, req Request) (json.RawMessage, protocol.Check) {
	state := protocol.Check{Engine: "rust-analyzer", State: "checked"}
	if e.reason != "" {
		state.State = "incomplete"
		state.Reason = e.reason
	}
	if !e.Contains(path) || !e.db.active() {
		return nil, protocol.Check{State: "notChecked", Reason: "rustProjectUnavailable"}
	}
	data, err := json.Marshal(struct {
		Request
		Path    string            `json:"path"`
		Changes map[string]string `json:"changes,omitempty"`
	}{req, e.files[path], e.changed})
	if err != nil {
		e.Close()
		return nil, protocol.Check{State: "incomplete", Reason: "rustInputError"}
	}
	raw := e.db.query(data)
	e.changed = nil
	if req.Method == "textDocument/diagnostic" {
		var report struct {
			Items    json.RawMessage
			Detached bool
		}
		if json.Unmarshal(raw, &report) == nil && report.Detached {
			state.State, state.Reason = "incomplete", "detachedRustFile"
		}
		raw = report.Items
		if !report.Detached && len(raw) > 0 {
			raw = e.compiler.merge(e.files[path], raw, &state)
		}
	}
	if len(raw) == 0 {
		e.Close()
		return nil, protocol.Check{State: "incomplete", Reason: "rustAnalysisFailed"}
	}
	return raw, state
}

func (e *Engine) incomplete(reason string) {
	if e.reason == "" {
		e.reason = reason
	}
}

// Options selects the local Cargo feature and test view for a single session.
// None of these settings authorize Cargo execution or a network request.
type Options struct {
	sourceOnly  bool // immutable review sessions never use host dependencies
	AllFeatures bool
	AllTargets  bool
	SetTest     bool
	Cfgs        []string
}

// Load publishes the file list and compiler state only when the native
// database was created. A failed rebuild must not advertise stale files.
func (e *Engine) Load(root, target string, paths []string, read func(string) ([]byte, error), sdk string) error {
	return e.LoadWithOptions(root, target, paths, read, sdk, Options{})
}

// LoadSnapshot restricts navigation to the selected sources. Paths and text
// come from the same revision-checked reader. SDK discovery, the local Cargo
// registry and the compiler driver are deliberately unavailable.
func (e *Engine) LoadSnapshot(root, target string, paths []string, read func(string) ([]byte, error)) error {
	return e.LoadWithOptions(root, target, paths, read, "", Options{sourceOnly: true})
}

func (e *Engine) LoadWithOptions(root, target string, paths []string, read func(string) ([]byte, error), sdk string, options Options) error {
	e.Close()
	if !Available {
		return errors.New("rust analyzer disabled")
	}
	if err := options.Validate(); err != nil {
		return err
	}
	next := Engine{versions: map[string][sha256.Size]byte{}}
	track := func(path string) ([]byte, error) {
		data, err := read(path)
		if err != nil {
			next.missingInputs = true
		} else {
			next.versions[path] = sha256.Sum256(data)
		}
		return data, err
	}
	inputs, err := collectInputs(root, target, paths, track)
	if err != nil {
		return err
	}
	inputs.options = options
	p, limitation := inputs.resolve()
	next.reason = limitation
	if err := next.loadSources(&p, inputs, track); err != nil {
		return err
	}
	next.attachBuildOutputs(&p)
	inputs.applyWorkspaceCfgs(&p)
	if !options.sourceOnly {
		next.compiler = newCompilerProject(&p)
	}
	if options.sourceOnly || sdk == "" || !p.addSDK(sdk) {
		next.incomplete("rustStdlibUnavailable")
	}
	data, err := json.Marshal(&p)
	if err != nil {
		return err
	}
	next.db = create(data)
	if !next.db.active() {
		return errors.New("cannot create Rust analysis")
	}
	*e = next
	return nil
}

func (e *Engine) loadSources(p *project, inputs *cargoInputs, read func(string) ([]byte, error)) error {
	e.files = make(map[string]string)
	e.sizes = make(map[string]int)
	add := func(path string, data []byte) {
		e.bytes += len(data)
		e.files[path] = inputs.paths[path]
		e.sizes[path] = len(data)
		p.Files = append(p.Files, source{Path: inputs.paths[path], URI: protocol.FileURI(path), Text: string(data)})
	}
	for _, path := range slices.Sorted(maps.Keys(inputs.paths)) {
		if !inputs.selected(path) || inputs.manifests[inputs.owner(path)].registry {
			continue
		}
		data, err := read(path)
		if err != nil || !utf8.Valid(data) {
			e.incomplete("rustSourceUnavailable")
			continue
		}
		if e.bytes+len(data) > maxSourceBytes || len(e.files) >= maxSourceFiles {
			return errors.New("Rust source budget exceeded")
		}
		add(path, data)
	}
	// Workspace input always takes precedence. Either publish a complete,
	// verified package or leave it out, including edges to its missing root.
	skipped := map[string]bool{}
	for _, pkg := range inputs.registry {
		if !inputs.selectedDirs[pkg.dir] {
			continue
		}
		// Leave room for an unsaved edit on a full dependency graph.
		const editAllowance = 1 << 20
		if e.bytes+pkg.size > maxSourceBytes-editAllowance || len(e.files)+len(pkg.files) > maxSourceFiles {
			skipped[inputs.library(pkg.dir)] = true
			e.incomplete("rustDependenciesUnavailable")
			continue
		}
		for _, path := range slices.Sorted(maps.Keys(pkg.files)) {
			add(path, pkg.files[path])
		}
	}
	if len(skipped) > 0 {
		p.Crates = slices.DeleteFunc(p.Crates, func(c crate) bool { return skipped[c.Root] })
		for _, c := range p.Crates {
			maps.DeleteFunc(c.Deps, func(_, root string) bool { return skipped[root] })
		}
	}
	return nil
}

func (e *Engine) attachBuildOutputs(p *project) {
	e.graphInputs = map[string]bool{}
	builds := map[string]*buildOutput{}
	for _, k := range p.Crates {
		if k.ProcMacro {
			e.graphInputs[k.Root] = true
		}
		if k.buildPath != "" {
			e.graphInputs[k.buildPath] = true
			builds[k.buildPath] = nil
		}
	}
	// Use the exact same version as the virtual source tree, including
	// editor overlays. A change to these files invalidates the whole graph.
	for _, f := range p.Files {
		if _, wanted := builds[f.Path]; wanted {
			builds[f.Path] = literalBuild(f.Text)
		}
	}
	for i := range p.Crates {
		k := &p.Crates[i]
		if k.buildPath != "" {
			k.Build = builds[k.buildPath]
			if k.Build == nil {
				e.incomplete("rustGeneratedCode")
			}
		}
	}
}

// SDK discovery is only called from ordinary workspace sessions. Reading
// rust-src is optional and never launches rustup, cargo or rustc.
var compilerSysroot string // bound to the optional compiler at build time

func SDK() string {
	if path := os.Getenv("RUST_SRC_PATH"); filepath.IsAbs(path) {
		return path
	}
	if filepath.IsAbs(compilerSysroot) {
		return filepath.Join(compilerSysroot, "lib", "rustlib", "src", "rust", "library")
	}
	home := os.Getenv("RUSTUP_HOME")
	if home == "" {
		if user, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(user, ".rustup")
		}
	}
	if !filepath.IsAbs(home) {
		return ""
	}
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	platform := map[string]string{"linux": "unknown-linux-gnu", "darwin": "apple-darwin"}[runtime.GOOS]
	if arch == "" || platform == "" {
		return ""
	}
	return filepath.Join(home, "toolchains", "stable-"+arch+"-"+platform, "lib", "rustlib", "src", "rust", "library")
}

func (p *project) addSDK(root string) bool {
	var files []source
	var libs []crate
	var size int64
	deps := map[string]string{}
	names := []string{"core", "alloc", "std"}
	// Expose proc_macro::TokenStream and its trait implementations as SDK
	// source. This does not compile or execute any procedural macro.
	if slices.ContainsFunc(p.Crates, func(k crate) bool { return k.ProcMacro }) {
		if info, err := os.Stat(filepath.Join(root, "proc_macro", "src", "lib.rs")); err == nil && info.Mode().IsRegular() {
			names = append(names, "proc_macro")
		}
	}
	for _, name := range names {
		dir := filepath.Join(root, name, "src")
		lib := "/sdk/" + name + "/src/lib.rs"
		found := false
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !d.Type().IsRegular() || !strings.HasSuffix(path, ".rs") {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			size += info.Size()
			if size > maxSDKBytes || len(files) >= maxSDKFiles {
				return errors.New("SDK too large")
			}
			rel, _ := filepath.Rel(root, path)
			virtual := "/sdk/" + filepath.ToSlash(rel)
			if virtual == lib {
				found = true
			}
			files = append(files, source{virtual, protocol.FileURI(path), "", path})
			return nil
		})
		if err != nil || !found {
			return false
		}
		libs = append(libs, crate{Name: name, Root: lib, Edition: "2024", SDK: true, Deps: maps.Clone(deps)})
		deps[name] = lib
	}
	for i := range p.Crates {
		maps.Copy(p.Crates[i].Deps, deps)
	}
	p.Files = append(p.Files, files...)
	p.Crates = append(p.Crates, libs...)
	p.addSDKVendors(root, libs, maxSDKFiles-len(files), maxSDKBytes-size)
	return true
}

func virtualDir(root, dir string) string {
	rel, _ := filepath.Rel(root, dir)
	return filepath.ToSlash(filepath.Join("/src", rel))
}
