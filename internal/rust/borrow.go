package rust

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

// rustc is a process-global library. Keep at most one analysis active and
// never reuse a type context, dep metadata or an overlay across sessions.
var compilerLock sync.Mutex

type compilerProject struct {
	crates    []crate
	files     map[string]string
	lastPath  string
	lastItems []protocol.Diagnostic
	lastState string
}

func newCompilerProject(p *project) *compilerProject {
	if !compilerEnabled || len(p.Crates) > 32 {
		return nil
	}
	c := &compilerProject{crates: make([]crate, len(p.Crates)), files: make(map[string]string, len(p.Files))}
	for i, krate := range p.Crates {
		c.crates[i] = krate
		c.crates[i].Deps = maps.Clone(krate.Deps)
	}
	for _, f := range p.Files {
		c.files[f.Path] = f.Text
	}
	return c
}
func (c *compilerProject) update(path, text string) {
	if c != nil && c.files[path] != text {
		c.files[path] = text
		c.lastPath = ""
		c.lastState = ""
		c.lastItems = nil
	}
}
func (c *compilerProject) merge(path string, data json.RawMessage, state *protocol.Check) json.RawMessage {
	if c == nil {
		state.BorrowCheck = "unavailable"
		return data
	}
	if c.lastPath != path {
		c.lastItems, c.lastState = c.check(path)
		c.lastPath = path
	}
	state.BorrowCheck = c.lastState
	if len(c.lastItems) == 0 {
		return data
	}
	var items []protocol.Diagnostic
	if json.Unmarshal(data, &items) != nil {
		return data
	}
	for _, d := range c.lastItems {
		if !slices.ContainsFunc(items, func(i protocol.Diagnostic) bool {
			return i.Code == d.Code && i.Range.Start.Line == d.Range.Start.Line && (i.Range.Contains(d.Range.Start) || d.Range.Contains(i.Range.Start) || !borrowError(d.Code))
		}) && len(items) < 100 {
			items = append(items, d)
		}
	}
	result, _ := json.Marshal(items)
	return result
}

type rustcMessage struct {
	Level   string
	Message string
	Code    struct{ Code string }
	Spans   []struct {
		File    string `json:"file_name"`
		Primary bool   `json:"is_primary"`
		Start   int    `json:"byte_start"`
		End     int    `json:"byte_end"`
	}
}

func (c *compilerProject) check(path string) ([]protocol.Diagnostic, string) {
	compilerLock.Lock()
	defer compilerLock.Unlock()
	var source bytes.Buffer
	for _, file := range slices.Sorted(maps.Keys(c.files)) {
		text := c.files[file]
		if strings.ContainsRune(file, 0) || strings.ContainsRune(text, 0) {
			return nil, "unsupportedInput"
		}
		source.WriteString(file)
		source.WriteByte(0)
		source.WriteString(text)
		source.WriteByte(0)
	}
	byRoot := map[string]crate{}
	for _, k := range c.crates {
		byRoot[k.Root] = k
	}
	// Build only metadata for dependency crates. Compiler-generated paths
	// never use package names. Remove all metadata before returning.
	temp := ""
	defer func() {
		if temp != "" {
			_ = os.RemoveAll(temp)
		}
	}()
	meta := map[string]string{}
	active := map[string]bool{}
	unsupported := false
	var check func(crate, bool) ([]byte, bool)
	check = func(k crate, dep bool) ([]byte, bool) {
		if active[k.Root] || k.ProcMacro || k.Root == "" || !packageName.MatchString(k.Name) {
			return nil, false
		}
		active[k.Root] = true
		defer delete(active, k.Root)
		args := []string{k.Root, k.Edition, strings.ReplaceAll(k.Name, "-", "_"), "lib", ""}
		if k.Kind != "" {
			args[3] = k.Kind
		}
		var deps []string
		for _, name := range slices.Sorted(maps.Keys(k.Deps)) {
			if !packageName.MatchString(name) {
				return nil, false
			}
			root := k.Deps[name]
			if meta[root] == "" {
				if _, ok := check(byRoot[root], true); !ok {
					return nil, false
				}
			}
			deps = append(deps, strings.ReplaceAll(name, "-", "_")+"="+meta[root])
		}
		if dep {
			if temp == "" {
				var err error
				temp, err = os.MkdirTemp("", "one-lsp-rmeta-")
				if err != nil {
					return nil, false
				}
			}
			args[4] = filepath.Join(temp, fmt.Sprintf("libdep%d.rmeta", len(meta)))
		}
		args = append(args, deps...)
		args = append(args, "")
		args = append(args, k.Features...)
		args = append(args, "")
		if k.Build != nil {
			args = append(args, k.Build.Cfg...)
		}
		args = append(args, "")
		var input bytes.Buffer
		for _, arg := range args {
			if strings.ContainsRune(arg, 0) {
				return nil, false
			}
			input.WriteString(arg)
			input.WriteByte(0)
		}
		input.Write(source.Bytes())
		out := runCompiler(input.Bytes())
		if string(out) == "unsupportedInput" {
			unsupported = true
			return nil, false
		}
		if out == nil {
			return nil, false
		}
		if dep {
			if stat, err := os.Stat(args[4]); err != nil || stat.Size() == 0 {
				return nil, false
			}
			meta[k.Root] = args[4]
		}
		return out, true
	}
	var items []protocol.Diagnostic
	text := c.files[path]
	var pos func(int) protocol.Position
	status := "unavailable"
	// Library and binary roots can both include a module. Check each crate
	// from the same Cargo package and only emit spans in the requested file.
	for _, k := range c.crates {
		if k.Dir != "" && !strings.HasPrefix(path, k.Dir+"/") {
			continue
		}
		if _, ok := byRoot[path]; ok && path != k.Root {
			continue
		}
		out, ok := check(k, false)
		if unsupported {
			return nil, "unsupportedInput"
		}
		if !ok {
			continue
		}
		status = "rustc"
		for _, line := range bytes.Split(out, []byte{'\n'}) {
			if len(line) == 0 {
				continue
			}
			var d rustcMessage
			if json.Unmarshal(line, &d) != nil {
				status = "incomplete"
				continue
			}
			if d.Level != "error" || len(d.Spans) == 0 {
				continue
			}
			// Region inference also emits diagnostics without a numbered
			// error code, e.g. a reference returned with the wrong lifetime.
			if d.Code.Code == "" && (strings.Contains(d.Message, "lifetime") || strings.Contains(d.Message, "borrow")) {
				d.Code.Code = "rustc.borrow"
			}
			if !borrowError(d.Code.Code) {
				status = "incomplete"
				// A missing dependency or syntax error can prevent region
				// inference. Leave those to the IDE graph, which knows the
				// loaded modules. Preserve other compiler errors verbatim.
				switch d.Code.Code {
				case "", "E0432", "E0433", "E0463", "E0583":
					continue
				}
			}
			for _, span := range d.Spans {
				if !span.Primary || span.File != path || span.Start < 0 || span.Start > span.End || span.End > len(text) {
					continue
				}
				if pos == nil {
					pos = syntax.Positions([]byte(text))
				}
				items = append(items, protocol.Diagnostic{Range: protocol.Range{Start: pos(span.Start), End: pos(span.End)}, Code: d.Code.Code, Message: d.Message, Source: "one-lsp/rustc", Severity: 1})
			}
		}
	}
	return items, status
}

// rust-analyzer owns resolution, lint and type diagnostics. Supplement it
// with rustc's actual move, initialization, region and borrow errors.
func borrowError(code string) bool {
	switch code {
	case "rustc.borrow", "E0106", "E0261", "E0310", "E0311", "E0373", "E0381", "E0382", "E0384", "E0495", "E0499", "E0500", "E0501", "E0502", "E0503", "E0505", "E0506", "E0507", "E0508", "E0509", "E0515", "E0521", "E0524", "E0594", "E0596", "E0597", "E0621", "E0713", "E0716", "E0793":
		return true
	}
	return false
}
