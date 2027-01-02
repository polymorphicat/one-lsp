package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Resolve only literal relative paths and the built-in script directory.
// Never expand a provider, wildcard, escape, environment or subexpression.
func powerShellSourcePath(raw string) string {
	expand := true
	if len(raw) > 1 && (raw[0] == '\'' || raw[0] == '"') && raw[len(raw)-1] == raw[0] {
		expand = raw[0] != '\''
		raw = raw[1 : len(raw)-1]
	}
	path := strings.ReplaceAll(raw, "\\", "/")
	if root, tail, ok := strings.Cut(path, "/"); ok && expand &&
		(strings.EqualFold(root, "$PSScriptRoot") || strings.EqualFold(root, "${PSScriptRoot}")) {
		path = "./" + tail
	}
	if (!strings.HasPrefix(path, "./") && !strings.HasPrefix(path, "../")) ||
		!strings.HasSuffix(strings.ToLower(path), ".ps1") ||
		strings.ContainsAny(path, "$`*?[]:~'\"\x00\r\n") {
		return ""
	}
	return path
}

func powerShellStatement(n *ts.Node) bool {
	pipeline := n.Parent()
	return pipeline != nil && pipeline.Kind() == "pipeline" && pipeline.NamedChildCount() == 1 &&
		pipeline.Parent() != nil && pipeline.Parent().Kind() == "statement_list"
}

func (ps *powerShellScan) command(n *ts.Node) {
	id := n.ChildByFieldName("command_name")
	if id == nil || id.IsMissing() {
		ps.children(n)
		return
	}
	operator := ""
	if first := n.NamedChild(0); first != nil && first.Kind() == "command_invokation_operator" {
		operator = ps.text(first)
	}
	name := ps.text(id)
	if operator == "." {
		// A dot source is an edge only as a standalone statement. Use the
		// same visibility ranges as shell scripts, including function-local
		// sources and a barrier when a computed path may replace commands.
		spec := powerShellSourcePath(name)
		if n.HasError() || !powerShellStatement(n) {
			spec = ""
		}
		if spec == "" {
			ps.walk(id)
			spec = shellUnknownSource
		}
		ps.walk(n.ChildByFieldName("command_elements"))
		ps.file.imports = append(ps.file.imports, spec)
		ps.reference(id, binding{module: spec, span: ps.region})
		ps.source = ps.span(id)
		return
	}
	if powerShellName(name) && !id.HasError() {
		ps.read(id, strings.ToLower(name), "")
	}
	ps.children(n)
}

// Filter direct sources by the use site and transitive ones by file scope.
// Conflicting exports and incomplete source graphs provide no unique owner.
func (idx *Index) powerShellIncluded(start *file, name string, at protocol.Position) protocol.Location {
	sources, ok := idx.powerShellSources(start, at)
	if !ok {
		return protocol.Location{}
	}
	var found protocol.Location
	for _, f := range sources {
		if t, ok := f.exports[name]; ok && (f != start || protocol.Compare(t.span.Start, at) <= 0) {
			if t.module != "" || found.URI != "" {
				return protocol.Location{}
			}
			found = protocol.Location{URI: f.uri, Range: t.span}
		}
	}
	return found
}

func (idx *Index) powerShellSources(start *file, at protocol.Position) ([]*file, bool) {
	seen := map[*file]bool{start: true}
	queue := []*file{start}
	for i := 0; i < len(queue); i++ {
		f := queue[i]
		for _, spec := range f.visibleShellSources(at, f == start) {
			dep := idx.imported(f, spec)
			if dep == nil || dep.uri == start.uri || len(seen) > 256 {
				return nil, false
			}
			if !seen[dep] {
				seen[dep] = true
				queue = append(queue, dep)
			}
		}
	}
	return queue, true
}

// Only a resolved function body is an implementation. A variable with the
// same name or a dot source path cannot serve as a command body.
func (idx *Index) PowerShellImplementation(uri string, at protocol.Position) []protocol.Location {
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return nil
	}
	f := idx.files[protocol.FilePath(defs[0].URI)]
	if f == nil || f.lang != "powershell" {
		return nil
	}
	body := func(items []symbol) bool {
		for _, item := range items {
			if item.kind == 12 && item.span == defs[0].Range {
				return true
			}
		}
		return false
	}
	if body(f.outline) {
		return defs
	}
	for _, group := range f.members {
		if body(group.items) {
			return defs
		}
	}
	return nil
}
