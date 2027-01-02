package lexical

import (
	"bytes"
	"regexp"
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Build a request-local translation unit for definition lookups. In
// particular, do not put the selected branch back in the shared index.
func (idx *Index) cppSiteUnit(f *file, at protocol.Position, read func(string) []byte) (*cppUnit, int) {
	src := read(protocol.FilePath(f.uri))
	if len(src) > 4<<20 {
		return nil, 0
	}
	off, ok := protocol.Offset(string(src), at)
	if !ok || off >= len(src) {
		return nil, 0
	}
	u := &cppUnit{file: f, src: src}
	idx.cppRepairEarlierReturn(u, off)
	idx.cppHeaderCondition(u, off, read)
	return u, off
}

// A file can begin by importing a feature header followed by #ifdef on a
// macro from that header. Resolve just that group, just for this definition
// request. The persisted caller cannot bake in the header's current contents.
func (idx *Index) cppHeaderCondition(u *cppUnit, off int, read func(string) []byte) {
	if len(u.imports) == 0 || len(u.includeLines) == 0 || len(u.src) > 1<<20 ||
		!bytes.Contains(u.src[:off], []byte("ifdef")) || slices.Contains(u.optional, 0) {
		return
	}
	p := ts.NewParser()
	defer p.Close()
	if p.SetLanguage(Grammar("unit.cpp")) != nil {
		return
	}
	tree := syntax.Parse(p, u.src)
	if tree == nil {
		return
	}
	defer tree.Close()
	first := tree.RootNode().NamedChild(0)
	for first != nil && first.Kind() == "comment" {
		first = first.NextNamedSibling()
	}
	if first == nil || first.Kind() != "preproc_include" || first.HasError() || first.StartPosition().Row != uint(u.includeLines[0]) {
		return
	}
	group := first.NextNamedSibling()
	for group != nil && group.Kind() == "comment" {
		group = group.NextNamedSibling()
	}
	if group == nil || group.Kind() != "preproc_ifdef" || group.StartByte() >= uint(off) || group.EndByte() <= uint(off) {
		return
	}
	id := group.ChildByFieldName("name")
	if id == nil || id.IsMissing() || id.Kind() != "identifier" {
		return
	}
	key := id.Utf8Text(u.src)
	// An explicit flag was already used to derive the caller's active
	// nodes. Do not mix its projection with a contradictory include.
	if flags := idx.flagsFor(protocol.FilePath(u.uri)); flags != nil {
		if _, configured := flags.macros[key]; configured {
			return
		}
	}
	h := idx.imported(u.file, u.imports[0])
	if h == nil || h == u.file || !confirmedHeaderDefine(p, h, key, read) {
		return
	}
	pp := nativeConditions{src: u.src, local: map[string]macroSetting{key: {defined: true}}}
	pp.selectBranch(group)
	if pp.active == nil || pp.active[off] != u.src[off] {
		return
	}
	idx.cppRescan(u, pp.active)
}

func (idx *Index) cppRescan(u *cppUnit, src []byte) {
	b, err := idx.scanTree(protocol.FilePath(u.uri), src)
	if err != nil {
		return
	}
	// Rebuild optional include edges in a private index. Never promote an
	// optional header for a future request, another session or a rename.
	tmp := New()
	tmp.finish(u.uri, b)
	u.file, u.src = b.file, src
}

// The last reachable definition must be unconditional and must survive to the
// end of the header. In particular another include can change even a seemingly
// unique macro. Only closing header guards may follow the definition.
func confirmedHeaderDefine(p *ts.Parser, h *file, key string, read func(string) []byte) bool {
	sym, ok := h.exports[key]
	if !ok || sym.module != "" || !slices.ContainsFunc(h.outline, func(s symbol) bool { return s.name == key && s.kind == 14 && s.span == sym.span }) {
		return false
	}
	src := read(protocol.FilePath(h.uri))
	if len(src) == 0 || len(src) > 1<<20 {
		return false
	}
	off, ok := protocol.Offset(string(src), sym.span.Start)
	if !ok || off >= len(src) {
		return false
	}
	tree := syntax.Parse(p, src)
	if tree == nil {
		return false
	}
	defer tree.Close()
	node := tree.RootNode().NamedDescendantForByteRange(uint(off), uint(off+1))
	if node == nil || node.Kind() != "identifier" || node.Utf8Text(src) != key || unknownNativeCondition(node, src, nil) {
		return false
	}
	decl := node.Parent()
	if decl == nil || decl.Kind() != "preproc_def" || decl.HasError() {
		return false
	}
	for line := range bytes.Lines(src[decl.EndByte():]) {
		trim := bytes.TrimSpace(line)
		if !bytes.Contains(trim, []byte("#")) {
			continue
		}
		suffix, closing := bytes.CutPrefix(trim, []byte("#endif"))
		suffix = bytes.TrimSpace(suffix)
		if !closing || len(suffix) > 0 && !bytes.HasPrefix(suffix, []byte("//")) {
			return false
		}
	}
	return true
}

var cppGuardedReturn = regexp.MustCompile(`\breturn[ \t]*\r?\n[ \t]*#[ \t]*if`)

// A directive between "return" and the expression may make the C++
// grammar swallow later functions into an unterminated #if node. Match
// the actual directives first. We can ignore an optional fragment of an
// earlier return expression when it cannot declare anything or change
// preprocessor state. Never do this for a query inside that expression.
func (idx *Index) cppRepairEarlierReturn(u *cppUnit, off int) {
	if !u.partial || len(u.src) > 1<<20 || !cppGuardedReturn.Match(u.src[:off]) {
		return
	}
	p := ts.NewParser()
	defer p.Close()
	if p.SetLanguage(Grammar("unit.cpp")) != nil {
		return
	}
	tree := syntax.Parse(p, u.src)
	if tree == nil {
		return
	}
	defer tree.Close()
	root := tree.RootNode()
	for n := root.NamedDescendantForByteRange(uint(off), uint(off+1)); n != nil; n = n.Parent() {
		if !n.HasError() || n.Kind() != "preproc_if" && n.Kind() != "preproc_ifdef" {
			continue
		}
		head := bytes.TrimSpace(u.src[:n.StartByte()])
		before := len(head) - len("return")
		if !bytes.HasSuffix(head, []byte("return")) || before > 0 && cppWord(head[before-1]) {
			return
		}
		shape := directiveSource(u.src, root)
		if shape == nil {
			return
		}
		groups := syntax.Parse(p, shape)
		if groups == nil {
			return
		}
		defer groups.Close()
		group := groups.RootNode().NamedDescendantForByteRange(n.StartByte(), n.StartByte()+1)
		if group == nil || group.Kind() != n.Kind() || group.HasError() || group.EndByte() >= uint(off) || group.ChildByFieldName("alternative") != nil || group.ChildCount() < 2 {
			return
		}
		end := group.Child(group.ChildCount() - 1)
		if end.Kind() != "#endif" || end.IsMissing() || bytes.ContainsAny(u.src[group.StartByte()+1:end.StartByte()], "#{};") {
			return
		}
		if !bytes.Contains(u.src[group.EndByte():off], []byte("}")) {
			return
		}
		pp := nativeConditions{src: u.src}
		pp.mask(group.StartByte(), group.EndByte())
		idx.cppRescan(u, pp.active)
		return
	}
}
