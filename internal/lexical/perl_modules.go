package lexical

import (
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A Perl module name is never a filesystem path. Only conventional,
// workspace-local layouts participate. An unknown @INC order cannot pick
// a winner when both files exist.
func perlPackage(name string) bool {
	for part := range strings.SplitSeq(name, "::") {
		if !macroIdentifier(part) {
			return false
		}
	}
	return true
}

func perlPath(root, spec string, known func(string) bool) string {
	if !perlPackage(spec) {
		return ""
	}
	rel := strings.ReplaceAll(spec, "::", "/") + ".pm"
	lib, direct := filepath.Join(root, "lib", rel), filepath.Join(root, rel)
	if known(lib) {
		if known(direct) {
			return ""
		}
		return lib
	}
	if known(direct) {
		return direct
	}
	return ""
}

// Keep callable package members separate from names explicitly offered
// by Exporter. A request for an import is not itself proof of an export.
const perlExport = "\x00perl:export:"

type perlWord struct {
	name string
	span protocol.Range
}

func (p *perlScan) words(n *ts.Node) []perlWord {
	if n == nil || n.HasError() {
		return nil
	}
	// Exporter accepts literal lists, often split across multiple qw(...)
	// groups. A computed item invalidates the whole list.
	if n.Kind() == "list_expression" {
		var all []perlWord
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			part := n.NamedChild(i)
			if part.Kind() == "comment" {
				continue
			}
			words := p.literalWords(part)
			if len(words) == 0 {
				return nil
			}
			all = append(all, words...)
		}
		return all
	}
	return p.literalWords(n)
}

func (p *perlScan) literalWords(n *ts.Node) []perlWord {
	if n.Kind() != "quoted_word_list" && n.Kind() != "string_literal" {
		return nil
	}
	content := n.ChildByFieldName("content")
	if content == nil || content.NamedChildCount() != 0 {
		return nil
	}
	raw := p.text(content)
	if n.Kind() == "string_literal" && !macroIdentifier(raw) {
		return nil
	}
	pos := p.span(content).Start
	var words []perlWord
	for i := 0; i < len(raw); {
		switch raw[i] {
		case ' ', '\r', '\t', '\n':
			pos.Character++
			if raw[i] == '\n' {
				pos.Line++
				pos.Character = 0
			}
			i++
		default:
			start := i
			for i < len(raw) && !strings.ContainsRune(" \t\r\n", rune(raw[i])) {
				i++
			}
			if !macroIdentifier(raw[start:i]) {
				return nil
			}
			from := pos
			pos.Character += uint32(i - start)
			words = append(words, perlWord{raw[start:i], protocol.Range{Start: from, End: pos}})
		}
	}
	return words
}

func perlTop(n *ts.Node) bool {
	parent := n.Parent()
	return parent != nil && (parent.Kind() == "source_file" ||
		parent.Kind() == "block" && parent.Parent() != nil && parent.Parent().Kind() == "package_statement")
}

func (p *perlScan) load(n *ts.Node, pkg string) bool {
	if n.HasError() || pkg == "" {
		return false
	}
	var id, args *ts.Node
	if n.Kind() == "require_expression" {
		if stmt := n.Parent(); stmt == nil || stmt.Kind() != "expression_statement" || !perlTop(stmt) {
			return false
		}
		id = n.NamedChild(0)
		if id == nil || id.Kind() != "bareword" {
			return false
		}
	} else {
		if !perlTop(n) || n.Child(0).Kind() != "use" {
			return false
		}
		id = n.ChildByFieldName("module")
		args = n.NamedChild(n.NamedChildCount() - 1)
	}
	module := p.text(id)
	if !perlPackage(module) {
		return false
	}
	if !p.loaded[module] {
		p.file.imports = append(p.file.imports, module)
		p.loaded[module] = true
	}
	p.reference(id, binding{module: module, name: module})
	words := p.words(args)
	if module == "Exporter" && len(words) == 1 && words[0].name == "import" {
		p.exporter[pkg] = true
		return true
	}
	for _, word := range words {
		key := pkg + "." + word.name
		to := binding{module: module, name: perlExport + module + "." + word.name}
		p.refs = append(p.refs, ref{word.span, to})
		if other, exists := p.aliases[key]; exists && other != to {
			to = binding{module: ambiguous}
		}
		p.aliases[key] = to
	}
	return true
}

func (p *perlScan) exportList(n, left, right *ts.Node, pkg string) {
	if n.HasError() || left.Child(0).Kind() != "our" || n.Parent().Kind() != "expression_statement" || !perlTop(n.Parent()) {
		return
	}
	name := p.text(left.ChildByFieldName("variable"))
	if name != "@EXPORT_OK" && name != "@EXPORT" {
		return
	}
	key := pkg + "." + name
	if _, exists := p.lists[key]; exists {
		p.lists[key] = nil
	} else {
		p.lists[key] = p.words(right)
	}
}

// Only a standalone literal initializer is proof of membership. Treat
// another use of the array as a potential write, including subscripts,
// list operations and passing a reference to an unknown subroutine.
// The declarator itself is handled by variable_declaration, never here.
func (p *perlScan) checkExportUse(n *ts.Node, pkg string) {
	id := n.NamedChild(0)
	if id == nil || id.Kind() != "varname" {
		return
	}
	name := p.text(id)
	if i := strings.LastIndex(name, "::"); i != -1 {
		pkg, name = name[:i], name[i+2:]
	}
	if name == "EXPORT" || name == "EXPORT_OK" {
		p.lists[pkg+".@"+name] = nil
	}
}

func (p *perlScan) publish() {
	for key, target := range p.top.names {
		if owner, _, ok := strings.Cut(key, "."); ok {
			if t, declared := p.exports[owner]; declared && t.module == "" {
				p.exports[key] = target
			}
		}
	}
	for list, words := range p.lists {
		owner, _, _ := strings.Cut(list, ".")
		if _, custom := p.top.names[owner+".import"]; custom || !p.exporter[owner] {
			continue
		}
		for _, word := range words {
			key := owner + "." + word.name
			if t, ok := p.exports[key]; ok && t.module == "" {
				p.exports[perlExport+key] = t
				p.refs = append(p.refs, ref{word.span, t})
			}
		}
	}
}
