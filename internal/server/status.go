package server

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime/metrics"
	"strings"
	"time"

	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

const Version = "0.29.0"

func serverInfo() map[string]any {
	return map[string]any{"name": "one-lsp", "version": Version, "pid": os.Getpid()}
}

type indexMemory struct {
	SymbolHintBytes uint64 `json:"symbolHintBytes,omitempty"`

	Go         footprint.Usage `json:"go"`
	TypeScript footprint.Usage `json:"typescript"`
	JavaScript footprint.Usage `json:"javascript"`
	Python     footprint.Usage `json:"python"`
	C          footprint.Usage `json:"c"`
	CPP        footprint.Usage `json:"cpp"`
	Rust       footprint.Usage `json:"rust"`
	CSharp     footprint.Usage `json:"csharp"`
	PHP        footprint.Usage `json:"php"`
	Dart       footprint.Usage `json:"dart"`
	Lua        footprint.Usage `json:"lua"`
	Zig        footprint.Usage `json:"zig"`
	Shell      footprint.Usage `json:"shellscript"`
	Clojure    footprint.Usage `json:"clojure"`
	Elixir     footprint.Usage `json:"elixir"`
	Haskell    footprint.Usage `json:"haskell"`
	Julia      footprint.Usage `json:"julia"`
	Perl       footprint.Usage `json:"perl"`
	PowerShell footprint.Usage `json:"powershell"`
	R          footprint.Usage `json:"r"`
	Ruby       footprint.Usage `json:"ruby"`
	SQL        footprint.Usage `json:"sql"`
	Swift      footprint.Usage `json:"swift"`
	Config     footprint.Usage `json:"buildInputs"`
	Build      footprint.Usage `json:"jvmBuild"`
	CMake      footprint.Usage `json:"cmake"`
	Groovy     footprint.Usage `json:"groovy"`
	Scala      footprint.Usage `json:"scala"`
	Kotlin     footprint.Usage `json:"kotlin"`
	Java       footprint.Usage `json:"java"`
	Gradle     footprint.Usage `json:"gradleKts"`
	SharedJVM  uint64          `json:"jvmSharedBytes"`
}

type serverStatus struct {
	TSProject     *tsProjectStatus    `json:"typescriptReferenceProject,omitempty"`
	GoCheckMemory *golang.CheckMemory `json:"goCheckMemory,omitempty"`
	ProcessMemory *ProcessMemory      `json:"processMemory,omitempty"`
	RustHeapBytes uint64              `json:"rustHeapBytes,omitempty"`
	RustAnalysis  *rust.Status        `json:"rustAnalysis,omitempty"`
	coverage
	ServerVersion string              `json:"serverVersion"`
	Shared        *poolStatus         `json:"sharedIndex,omitempty"`
	Cache         indexcache.Stats    `json:"cache"`
	StartupMS     int64               `json:"startupMs"`
	IndexMemory   indexMemory         `json:"indexMemory"`
	PID           int                 `json:"pid"`
	MemoryBytes   uint64              `json:"memoryBytes"`
	MemoryKind    string              `json:"memoryKind"`
	Files         int                 `json:"files"`
	Jars          int                 `json:"jars"`
	State         protocol.ParseState `json:"state,omitempty"`
	Version       *int                `json:"version,omitempty"`
}

func (w *workspace) stats() serverStatus {
	info := serverStatus{RustHeapBytes: rust.LiveBytes(), RustAnalysis: w.rust.Status(), coverage: w.manifest.status(), ServerVersion: Version,
		Shared: w.poolStatus(),
		Cache:  w.cache.Stats(), StartupMS: w.startupMS, PID: os.Getpid(), Files: w.index.FileCount() + w.goIndex.FileCount(),
		MemoryBytes: residentBytes(), MemoryKind: "rss",
	}
	if w.cacheFailed {
		info.Cache.Errors++
	}
	if info.MemoryBytes == 0 {
		// A Go heap sample is not equivalent to the process working set.
		samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		metrics.Read(samples)
		info.MemoryKind, info.MemoryBytes = "goHeap", samples[0].Value.Uint64()
	}
	mem := &info.IndexMemory
	if w.manifest != nil {
		if p := w.manifest.tsProject; p != nil {
			status := p.status
			status.Building = p.building()
			info.TSProject = &status
		}
		mem.SymbolHintBytes = uint64((len(w.manifest.symbolHints) + len(w.manifest.tsWords)) * len(symbolHint{}) * 8)
	}
	mem.Config = w.syntax.CompilationUsage()
	mem.Go = w.goIndex.Usage()
	mem.Go.Bytes += footprint.Entries(w.goOutputs)
	if w.manifest != nil {
		mem.Go.Bytes += footprint.Entries(w.manifest.goReady)
	}
	mem.Scala = w.index.ScalaUsage()
	mem.Groovy = w.index.GroovyUsage()
	mem.Build = w.index.BuildUsage()
	lexicalUsage := map[string]*footprint.Usage{
		"cmake": &mem.CMake, "typescript": &mem.TypeScript, "javascript": &mem.JavaScript, "python": &mem.Python, "c": &mem.C,
		"cpp": &mem.CPP, "rust": &mem.Rust, "csharp": &mem.CSharp, "php": &mem.PHP, "shellscript": &mem.Shell,
		"dart": &mem.Dart, "lua": &mem.Lua, "zig": &mem.Zig,
		"clojure":    &mem.Clojure,
		"elixir":     &mem.Elixir,
		"haskell":    &mem.Haskell,
		"julia":      &mem.Julia,
		"perl":       &mem.Perl,
		"powershell": &mem.PowerShell,
		"r":          &mem.R,
		"ruby":       &mem.Ruby,
		"sql":        &mem.SQL,
		"swift":      &mem.Swift,
	}
	for lang, usage := range lexicalUsage {
		*usage = w.syntax.Usage(lang)
	}
	if w.manifest != nil && w.manifest.tsEditor != nil {
		for _, entry := range w.manifest.tsEditor.definitions {
			if entry != nil {
				if usage := lexicalUsage[sourceLanguage(entry.active)]; usage != nil {
					usage.Bytes += uint64(entry.size)
				}
			}
		}
	}
	if w.manifest != nil {
		for entry := w.manifest.tsReferences; entry != nil; entry = entry.older {
			if usage := lexicalUsage[sourceLanguage(entry.target.Path)]; usage != nil {
				usage.Bytes += uint64(entry.size)
			}
		}
	}
	info.Files += w.syntax.FileCount()
	mem.Kotlin, mem.Java, mem.Gradle = w.index.Usage()
	// Only the server's open buffers retain the document string. The Go
	// index additionally keeps its own byte slice for on-demand type checks.
	for uri, doc := range w.open {
		bytes := uint64(len(doc.Text))
		path := filePath(uri)
		lang := sourceLanguage(path)
		usage := lexicalUsage[lang]
		switch {
		case w.compilationRoot(path) != "":
			mem.Config.Bytes += bytes
		case cargoConfig(path) || tsConfig(path) || dartConfig(path):
			mem.Config.Files++
			mem.Config.Bytes += bytes
		case strings.HasSuffix(uri, ".go"):
			mem.Go.Bytes += bytes
		case lang == "maven" || lang == "gradle":
			mem.Build.Bytes += bytes
		case lang == "groovy":
			mem.Groovy.Bytes += bytes
		case lang == "scala":
			mem.Scala.Bytes += bytes
		case strings.HasSuffix(uri, ".java"):
			mem.Java.Bytes += bytes
		case usage != nil:
			usage.Bytes += bytes
		case protocol.GradleScript(uri) || strings.HasSuffix(uri, "/gradle/libs.versions.toml"):
			mem.Gradle.Bytes += bytes
		default:
			mem.Kotlin.Bytes += bytes
		}
	}
	for root, r := range w.reports {
		mem.SharedJVM += r.catalogBytes + w.index.SignatureBytes(root)
		info.Jars += r.Jars
	}
	return info
}

// A disk index entry alone cannot acknowledge an unsaved editor version.
func (w *workspace) status(uri string) serverStatus {
	info := w.stats()
	path := filePath(uri)
	switch {
	case uri == "":
		info.State = "idle"
	case strings.HasPrefix(uri, "one-lsp:/sources/"):
		info.State = "source"
	case strings.HasPrefix(uri, "one-lsp:"):
		info.State = "signature"
	case !w.syncs(path):
		info.State = "unsupported"
	default:
		info.State = "pending"
		if d, ok := w.open[uri]; ok {
			info.State, info.Version = d.parseState, &d.Version
		}
	}
	return info
}

type indexProgress struct {
	serverStatus
	Phase string `json:"phase"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
	Root  int    `json:"root"`
	Roots int    `json:"roots"`
}

type progressReporter struct {
	send        func(indexProgress)
	legacy      bool
	root, roots int
	phase       string
	last        time.Time
}

func (p *progressReporter) due(phase string) bool {
	if p.phase == phase && time.Since(p.last) < 150*time.Millisecond {
		return false
	}
	p.phase, p.last = phase, time.Now()
	return true
}

func (w *workspace) progress(phase string, done, total int) {
	p := w.reporter
	if p == nil {
		return
	}
	// Core 0.15 requests status but has no labels for the new phases.
	if p.legacy && (phase == "loading" || phase == "expanding") {
		phase = "sources"
	}
	if !p.due(phase) {
		return
	}
	stats := w.stats()
	if (phase == "discover" || p.root < p.roots) && stats.Coverage == "complete" {
		stats.Coverage = "partial"
	}
	p.send(indexProgress{stats, phase, done, total, p.root, p.roots})
}

func (w *workspace) runRoots(roots []string, run func(string)) {
	start := time.Now()
	for i, root := range roots {
		if w.ctx != nil && w.ctx.Err() != nil {
			break
		}
		if w.reporter != nil {
			w.reporter.root, w.reporter.roots = i+1, len(roots)
		}
		run(root)
	}
	w.cache.Flush()
	if w.startupMS == 0 {
		w.startupMS = max(1, time.Since(start).Milliseconds())
	}
	w.progress("ready", 0, 0)
}

func sendProgress(out io.Writer, p indexProgress) error {
	return sendNotification(out, "oneLsp/indexProgress", p)
}
func sendNotification(out io.Writer, method string, p any) error {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": p})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Content-Length: %d\r\n\r\n%s", len(body), body)
	return err
}

// Work-done progress is scoped to a client-supplied request token. The
// persistent mode and coverage belong to oneLsp/status, not to LSP's token.
type workDone struct {
	token json.RawMessage
	send  func(any)
	last  time.Time
}

func (w *workDone) report(phase string, done, total int) {
	if w.send == nil || len(w.token) == 0 || !w.last.IsZero() && time.Since(w.last) < 150*time.Millisecond {
		return
	}
	var token any
	if json.Unmarshal(w.token, &token) != nil {
		return
	}
	switch token.(type) {
	case string, float64:
	default:
		return
	}
	value := map[string]any{"kind": "report"}
	if w.last.IsZero() {
		value["kind"] = "begin"
		value["title"] = "One LSP"
	}
	w.last = time.Now()
	msg := "Loading sources"
	if phase == "expanding" {
		msg = "Expanding index"
	}
	if total > 0 {
		msg = fmt.Sprintf("%s (%d/%d)", msg, done, total)
	}
	value["message"] = msg
	w.send(map[string]any{"token": w.token, "value": value})
}
func (w *workDone) finish() {
	if !w.last.IsZero() {
		w.send(map[string]any{"token": w.token, "value": map[string]string{"kind": "end"}})
	}
}

func workProvider(enabled bool) any {
	if enabled {
		return map[string]bool{"workDoneProgress": true}
	}
	return true
}
