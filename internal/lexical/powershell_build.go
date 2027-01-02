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
	psFileArray   = regexp.MustCompile(`(?i)^(\$\w+)\s*=\s*@\(\s*`)
	psFiles       = regexp.MustCompile(`(?i)^(\$\w+)\s*=\s*Get-ChildItem\s+(\$\w+)\s+-File\s*\|\s*Select-Object\s+-Unique$`)
	psAppend      = regexp.MustCompile(`(?i)^(?:\$null\s*=\s*)?(\$\w+)\.AppendLine\("\. '\$\((\$\w+)\.FullName\)'"\)$`)
	psForeach     = regexp.MustCompile(`(?i)^foreach\s*\(\s*(\$\w+)\s+in\s+(\$\w+)\s*\)`)
	psNewBuffer   = regexp.MustCompile(`(?i)^(\$\w+)\s*=\s*\[System\.Text\.StringBuilder\]\s*""$`)
	psPrologue    = regexp.MustCompile(`(?i)^(?:\$null\s*=\s*)?(\$\w+)\.AppendLine\('\$\w+=\d+'\)$`)
	psInput       = regexp.MustCompile(`(?i)^(\$\w+)\s*=\s*Get-Content\s+(\$\w+)$`)
	psSwitch      = regexp.MustCompile(`(?i)^\$[a-z_]\w*$`)
	psSkipMarker  = regexp.MustCompile(`(?i)^(\$\w+)\s*=\s*\$false$`)
	psFileComment = regexp.MustCompile(`(?i)^\$null\s*=\s*(\$\w+)\.AppendLine\("# [\w ]+\$\w+"\)$`)
	psPathLabel   = regexp.MustCompile(`(?i)^(\$\w+)\s*=\s*\((\$\w+)\.FullName\s+-replace\s+\(\[regex\]::Escape\(\$PSScriptRoot\)\)\)(?:\.TrimStart\('[\\/]'\))*$`)
	psLineMarker  = regexp.MustCompile(`(?i)^(\$\w+)\s+-match\s+'[^']+'$`)
	psOnlyScripts = regexp.MustCompile(`(?i)^(\$\w+)\.FullName\s+-notlike\s+"\*\.ps1"$`)
	psWrite       = regexp.MustCompile(`(?i)^(\$\w+)\.ToString\(\)\s*\|\s*Set-Content\s+"(?:\$PSScriptRoot[\\/])[^"$\x60:*?]+\.psm1"(?:\s+-Encoding\s+\w+)?$`)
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
		files = append(files, strings.Clone(spec))
		if len(files) > 256 {
			return nil
		}
	}
	return files
}

// Return only direct statements in a block. Nested loops, functions and
// arbitrary if branches are not evidence of an unconditional dot source.
func psBuildStatements(n *ts.Node) []*ts.Node {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		switch child.Kind() {
		case "statement_block":
			return psBuildStatements(child)
		case "statement_list":
			var list []*ts.Node
			for j := uint(0); j < child.NamedChildCount(); j++ {
				stmt := child.NamedChild(j)
				if stmt.Kind() != "comment" {
					list = append(list, stmt)
				}
			}
			return list
		}
	}
	return nil
}

// A switch field is useful only when both alternatives are viable. Skip
// constants that would make one part of the build unreachable.
func psBuildFlag(text string) bool {
	switch strings.ToLower(text) {
	case "$true", "$false", "$null":
		return false
	}
	return psSwitch.MatchString(text)
}

// Accept a direct copy loop, optionally with line markers that toggle
// whether to emit the current line. Reject any other writes to the buffer.
func (ps *powerShellScan) copiesLines(loop *ts.Node, line, buffer, flag string) bool {
	if loop.Kind() != "foreach_statement" || strings.EqualFold(line, buffer) {
		return false
	}
	found := false
	for _, stmt := range psBuildStatements(loop) {
		guard := ""
		if stmt.Kind() == "if_statement" {
			body := psBuildStatements(stmt)
			if stmt.NamedChildCount() != 2 || len(body) != 1 {
				return false
			}
			guard, stmt = ps.text(stmt.NamedChild(0)), body[0]
		}
		text := ps.text(stmt)
		if strings.EqualFold(text, "$null = "+buffer+".AppendLine("+line+")") {
			if found || guard != "" && (flag == "" || !strings.EqualFold(guard, "-not "+flag)) {
				return false
			}
			found = true
			continue
		}
		marker := psLineMarker.FindStringSubmatch(guard)
		if flag == "" || marker == nil || !strings.EqualFold(marker[1], line) ||
			!strings.EqualFold(text, flag+" = $true") && !strings.EqualFold(text, flag+" = $false") {
			return false
		}
	}
	return found
}

func (ps *powerShellScan) inlineSetup(setup []*ts.Node, item, input, buffer string) (string, bool) {
	var flag string
	for _, s := range setup {
		text := ps.text(s)
		if comment := psFileComment.FindStringSubmatch(text); comment != nil && strings.EqualFold(comment[1], buffer) {
			continue
		}
		m := psPathLabel.FindStringSubmatch(text)
		if m != nil && strings.EqualFold(m[2], item) {
			if strings.EqualFold(m[1], input) || strings.EqualFold(m[1], buffer) {
				return "", false
			}
			continue
		}
		m = psSkipMarker.FindStringSubmatch(text)
		if m == nil || flag != "" || strings.EqualFold(m[1], input) || strings.EqualFold(m[1], buffer) {
			return "", false
		}
		flag = m[1]
	}
	return flag, true
}

// Some builds offer inlining as well as a dot-source mode. Require both
// paths to consume the same file variable and write to the same buffer.
func (ps *powerShellScan) inlineAlternative(branch *ts.Node, item, buffer string) []*ts.Node {
	if branch.NamedChildCount() != 3 || branch.NamedChild(2).Kind() != "else_clause" ||
		!psBuildFlag(ps.text(branch.NamedChild(0))) {
		return nil
	}
	body := psBuildStatements(branch)
	if len(body) < 2 {
		return nil
	}
	read := psInput.FindStringSubmatch(ps.text(body[0]))
	last := body[len(body)-1]
	loop := psForeach.FindStringSubmatch(ps.text(last))
	if read == nil || !strings.EqualFold(read[2], item) || loop == nil || !strings.EqualFold(loop[2], read[1]) {
		return nil
	}
	flag, ok := ps.inlineSetup(body[1:len(body)-1], item, read[1], buffer)
	if !ok || strings.EqualFold(read[1], buffer) || !ps.copiesLines(last, loop[1], buffer, flag) {
		return nil
	}
	dot := psBuildStatements(branch.NamedChild(2))
	if len(dot) == 2 && dot[0].Kind() == "if_statement" {
		guard := psOnlyScripts.FindStringSubmatch(ps.text(dot[0].NamedChild(0)))
		reject := psBuildStatements(dot[0])
		if guard == nil || !strings.EqualFold(guard[1], item) || dot[0].NamedChildCount() != 2 ||
			len(reject) != 1 || !strings.HasPrefix(strings.ToLower(ps.text(reject[0])), "throw ") {
			return nil
		}
		dot = dot[1:]
	}
	return dot
}

func (ps *powerShellScan) writesInputs(stmt *ts.Node, list, buffer string) bool {
	if stmt.Kind() != "foreach_statement" || stmt.HasError() {
		return false
	}
	loop := psForeach.FindStringSubmatch(ps.text(stmt))
	if loop == nil || !strings.EqualFold(loop[2], list) || strings.EqualFold(loop[1], buffer) {
		return false
	}
	body := psBuildStatements(stmt)
	if len(body) == 1 && body[0].Kind() == "if_statement" {
		body = ps.inlineAlternative(body[0], loop[1], buffer)
	}
	if len(body) != 1 || body[0].Kind() != "pipeline" {
		return false
	}
	appendLine := psAppend.FindStringSubmatch(ps.text(body[0]))
	return appendLine != nil && strings.EqualFold(appendLine[1], buffer) && strings.EqualFold(appendLine[2], loop[1])
}

// The matched statements must be adjacent, so a reassignment, Clear(),
// dynamic write or control-flow change invalidates the whole recipe.
func (ps *powerShellScan) buildRecipe(statements []*ts.Node) []string {
	if len(statements) < 5 || statements[0].Kind() != "pipeline" {
		return nil
	}
	text := ps.text(statements[0])
	array := psFileArray.FindStringSubmatch(text)
	if array == nil || !strings.HasSuffix(text, ")") {
		return nil
	}
	list := psFiles.FindStringSubmatch(ps.text(statements[1]))
	buffer := psNewBuffer.FindStringSubmatch(ps.text(statements[2]))
	if list == nil || buffer == nil || !strings.EqualFold(list[2], array[1]) || strings.EqualFold(list[1], buffer[1]) {
		return nil
	}
	i := 3
	if pre := statements[i]; pre.Kind() == "if_statement" {
		body := psBuildStatements(pre)
		if len(statements) < 6 || pre.NamedChildCount() != 2 || !psBuildFlag(strings.TrimPrefix(ps.text(pre.NamedChild(0)), "-not ")) || len(body) != 1 {
			return nil
		}
		header := psPrologue.FindStringSubmatch(ps.text(body[0]))
		if header == nil || !strings.EqualFold(header[1], buffer[1]) {
			return nil
		}
		i++
	}
	for _, stmt := range statements[:i+2] {
		if stmt.HasError() {
			return nil
		}
	}
	output := psWrite.FindStringSubmatch(ps.text(statements[i+1]))
	if output == nil || !strings.EqualFold(output[1], buffer[1]) || !ps.writesInputs(statements[i], list[1], buffer[1]) {
		return nil
	}
	return psBuildPaths(text[len(array[0]) : len(text)-1])
}

// Keep source-relative input patterns in the serialized namespace list.
// The matching files can differ by client and revision.
func (ps *powerShellScan) buildInputs(root *ts.Node) []string {
	if len(ps.src) > 1<<20 {
		return nil
	}
	statements := psBuildStatements(root)
	var matched []string
	for i := range statements {
		if paths := ps.buildRecipe(statements[i:]); len(paths) != 0 {
			if matched != nil {
				return nil
			}
			matched = paths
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
	if _, local := start.exports[key]; local {
		return protocol.Location{}
	}
	return idx.psProvider(idx.psBuildSelector(start, nil), key)
}

// A caller query has one destination. Check uniqueness in its module
// once, then test each prospective caller against the same input list.
func (idx *Index) psModuleCallers(dst *file, key string, target protocol.Location) func(string) bool {
	accept := idx.psBuildSelector(dst, nil)
	if idx.psProvider(accept, key) != target {
		return func(string) bool { return false }
	}
	return accept
}

func (idx *Index) psProvider(accept func(string) bool, key string) protocol.Location {
	if accept == nil {
		return protocol.Location{}
	}
	var result protocol.Location
	for file, other := range idx.files {
		t, ok := other.exports[key]
		if !ok || other.lang != "powershell" || !accept(file) {
			continue
		}
		if result.URI != "" || t.module != "" {
			return protocol.Location{}
		}
		result = protocol.Location{URI: other.uri, Range: t.span}
	}
	return result
}
