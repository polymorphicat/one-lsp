package lexical

import (
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A module assembled from PowerShell scripts can have commands that are
// invisible when opening one input on its own. Recognize a bounded, static
// build idiom. Never execute a script or ask the host to expand a glob.
const psModuleCommand = "\x00psModuleCommand"

var (
	psFileArray = regexp.MustCompile(`(?i)^(\$\w+)\s*=\s*@\(\s*`)
	psFiles     = regexp.MustCompile(`(?i)^(\$\w+)\s*=\s*Get-ChildItem\s+(\$\w+)\s+-File\s*\|\s*Select-Object\s+-Unique$`)
	psAppend    = regexp.MustCompile(`(?i)^(?:\$null\s*=\s*)?(\$\w+)\.AppendLine\("\. '\$\((\$\w+)\.FullName\)'"\)$`)
	psForeach   = regexp.MustCompile(`(?i)^foreach\s*\(\s*(\$\w+)\s+in\s+(\$\w+)\s*\)`)
	psAssign    = regexp.MustCompile(`(?i)^(\$\w+)\s*[-+*/%]?=`)
	psWrite     = regexp.MustCompile(`(?i)^(\$\w+)\.ToString\(\)\s*\|\s*Set-Content\s+"(?:\$PSScriptRoot[\\/])[^"$\x60:*?]+\.psm1"(?:\s+-Encoding\s+\w+)?$`)
)

// Only standalone, source-relative literals and whole-directory wildcards
// participate. Reject the entire array if any item is computed.
func psBuildPaths(body string) []string {
	var files []string
	for line := range strings.SplitSeq(body, "\n") {
		item := strings.TrimSpace(line)
		if item == "" || strings.HasPrefix(item, "#") {
			continue
		}
		item = strings.TrimSpace(strings.TrimSuffix(item, ","))
		if len(item) < 2 || item[0] != '"' || item[len(item)-1] != '"' {
			return nil
		}
		base, spec, ok := strings.Cut(strings.ReplaceAll(item[1:len(item)-1], "\\", "/"), "/")
		if !ok || !strings.EqualFold(base, "$PSScriptRoot") || strings.ContainsAny(spec, "\"$`:?[]~\x00") ||
			(!strings.HasSuffix(strings.ToLower(spec), ".ps1") && path.Base(spec) != "*") {
			return nil
		}
		for part := range strings.SplitSeq(spec, "/") {
			if part == "" || part == "." || part == ".." || part != "*" && strings.Contains(part, "*") {
				return nil
			}
		}
		files = append(files, spec)
		if len(files) > 256 {
			return nil
		}
	}
	return files
}

// Match a real pipeline inside a foreach body. A comment, example here-string,
// nested function or other loop cannot establish a module edge.
func psWriter(ps *powerShellScan, n *ts.Node, variable string) string {
	switch n.Kind() {
	case "pipeline":
		if m := psAppend.FindStringSubmatch(ps.text(n)); m != nil && strings.EqualFold(m[2], variable) {
			return m[1]
		}
	case "statement_block", "statement_list", "if_statement", "else_clause":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if found := psWriter(ps, n.NamedChild(i), variable); found != "" {
				return found
			}
		}
	}
	return ""
}

// Keep source-relative specification strings in the existing serialized
// namespace list. The matching files can differ by client and revision.
func (ps *powerShellScan) buildInputs(root *ts.Node) []string {
	var array, list, writer string
	var paths, matched []string
	for i := uint(0); i < root.NamedChildCount(); i++ {
		group := root.NamedChild(i)
		if group.Kind() != "statement_list" {
			continue
		}
		for j := uint(0); j < group.NamedChildCount(); j++ {
			stmt := group.NamedChild(j)
			text := ps.text(stmt)
			if stmt.Kind() == "foreach_statement" {
				if m := psForeach.FindStringSubmatch(text); m != nil && strings.EqualFold(list, m[2]) {
					if writer != "" {
						return nil
					}
					for k := uint(0); k < stmt.NamedChildCount(); k++ {
						if block := stmt.NamedChild(k); block.Kind() == "statement_block" {
							writer = psWriter(ps, block, m[1])
						}
					}
				}
				continue
			}
			if stmt.Kind() != "pipeline" {
				continue
			}
			if m := psAssign.FindStringSubmatch(text); m != nil &&
				(strings.EqualFold(m[1], array) || strings.EqualFold(m[1], list) || strings.EqualFold(m[1], writer)) {
				// A write after the emitted module cannot change its contents.
				if matched == nil {
					return nil
				}
				array, list, writer, paths = "", "", "", nil
			}
			if stmt.HasError() {
				continue
			}
			switch {
			case psFileArray.MatchString(text) && strings.HasSuffix(text, ")"):
				m := psFileArray.FindStringSubmatch(text)
				array, list, writer = m[1], "", ""
				paths = psBuildPaths(text[len(m[0]) : len(text)-1])
			case len(paths) > 0 && psFiles.MatchString(text):
				m := psFiles.FindStringSubmatch(text)
				if strings.EqualFold(m[2], array) {
					list = m[1]
				}
			case writer != "" && psWrite.MatchString(text):
				if strings.EqualFold(psWrite.FindStringSubmatch(text)[1], writer) {
					if matched != nil {
						return nil
					}
					matched = paths
				}
			}
		}
	}
	return matched
}

func (idx *Index) psBuildSelector(start *file, load func(string)) func(string) bool {
	root := idx.root(start.dir)
	if root == "" {
		return nil
	}
	build := filepath.Join(root, "build.ps1")
	if load != nil {
		load(build)
	}
	source := idx.files[build]
	if source == nil || len(source.spaces) == 0 {
		return nil
	}
	accept := func(candidate string) bool {
		if !strings.EqualFold(filepath.Ext(candidate), ".ps1") || idx.root(filepath.Dir(candidate)) != root {
			return false
		}
		rel, err := filepath.Rel(root, candidate)
		if err != nil {
			return false
		}
		for _, pattern := range source.spaces {
			if ok, _ := path.Match(pattern, filepath.ToSlash(rel)); ok {
				return true
			}
		}
		return false
	}
	if !accept(protocol.FilePath(start.uri)) {
		return nil
	}
	return accept
}

// PowerShellModuleFiles limits a pending lookup to the verified build inputs.
func (idx *Index) PowerShellModuleFiles(file string, load func(string)) func(string) bool {
	if f := idx.files[file]; f != nil && f.lang == "powershell" {
		return idx.psBuildSelector(f, load)
	}
	return nil
}

func (idx *Index) psModuleTarget(start *file, key string) protocol.Location {
	accept := idx.psBuildSelector(start, nil)
	if accept == nil {
		return protocol.Location{}
	}
	var result protocol.Location
	for file, other := range idx.files {
		t, ok := other.exports[key]
		if !ok || other.lang != "powershell" || !accept(file) {
			continue
		}
		if other == start || result.URI != "" || t.module != "" {
			return protocol.Location{}
		}
		result = protocol.Location{URI: other.uri, Range: t.span}
	}
	return result
}
