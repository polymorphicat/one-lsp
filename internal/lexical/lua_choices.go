package lexical

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type luaBranch struct {
	other, then, otherwise protocol.Range
	public                 bool
}

func luaArms(n *ts.Node) (*ts.Node, *ts.Node) {
	if n == nil || n.Kind() != "if_statement" {
		return nil, nil
	}
	alt := n.ChildByFieldName("alternative")
	if alt == nil || alt.Kind() != "else_statement" {
		return nil, nil // no exhaustive pair, or an intervening elseif
	}
	return n.ChildByFieldName("consequence"), alt.ChildByFieldName("body")
}

func luaSingleFunction(block *ts.Node) *ts.Node {
	var name *ts.Node
	for i, count := uint(0), block.NamedChildCount(); i < count; i++ {
		stmt := block.NamedChild(i)
		if stmt.IsExtra() {
			continue
		}
		if name != nil || stmt.Kind() != "function_declaration" || stmt.Child(0) == nil || stmt.Child(0).Kind() == "local" {
			return nil
		}
		name = stmt.ChildByFieldName("name")
	}
	return name
}

// A single public contract can document two definitions assigned to the
// same previously declared local, one in each arm of an if/else.
func (l *luaPass) documentedChoice(n *ts.Node, s *scope) {
	if prev := n.PrevNamedSibling(); prev == nil || prev.Kind() != "comment" {
		return
	}
	yes, no := luaArms(n)
	if yes == nil || no == nil {
		return
	}
	left, right := luaSingleFunction(yes), luaSingleFunction(no)
	if left == nil || right == nil || left.Kind() != "identifier" || right.Kind() != "identifier" || l.text(left) != l.text(right) {
		return
	}
	if _, ok := s.lookup(l.text(left)); !ok || !l.documented(n, left) {
		return
	}
	l.file.lua.branches[l.span(left)] = luaBranch{other: l.span(right), then: l.span(yes), otherwise: l.span(no), public: true}
}

// Only compare direct declarations in opposite arms of one exhaustive
// conditional. A declaration inside a nested block may not run at all.
func (l *luaPass) siblingBranch(n *ts.Node, first protocol.Range) *ts.Node {
	body := n.Parent()
	if body == nil || body.Kind() != "block" {
		return nil
	}
	alt := body.Parent()
	if alt == nil || alt.Kind() != "else_statement" {
		return nil
	}
	branch := alt.Parent()
	yes, no := luaArms(branch)
	if yes == nil || no == nil || !l.span(yes).Contains(first.Start) {
		return nil
	}
	for i, count := uint(0), yes.NamedChildCount(); i < count; i++ {
		stmt := yes.NamedChild(i)
		if stmt.Kind() != n.Kind() {
			continue
		}
		name := stmt.ChildByFieldName("name")
		if stmt.Kind() == "assignment_statement" {
			name = stmt.NamedChild(0)
		}
		if name != nil && l.span(name).Contains(first.Start) {
			return branch
		}
	}
	return nil
}

// Ordinary writes still refer to the first slot. Two declarations of the same
// table method in mutually exclusive blocks have separate function bodies.
func (l *luaPass) branchMethod(n *ts.Node, obj *luaValue, id *ts.Node, value *luaValue) bool {
	if obj == nil || obj.table == nil || id == nil || id.IsMissing() {
		return false
	}
	prior, ok := obj.table.names[l.text(id)]
	if !ok || prior.module != "" || l.reassigned[prior.span] {
		return false
	}
	previous := l.values[prior.span]
	if previous == nil || previous.kind != "function" || previous.anchor != prior.span {
		return false
	}
	yes, no := luaArms(l.siblingBranch(n, prior.span))
	if yes == nil || no == nil {
		return false
	}
	other := l.local(&scope{}, id, value, 6)
	l.file.lua.branches[prior.span] = luaBranch{other: other.span, then: l.span(yes), otherwise: l.span(no)}
	return true
}

func (idx *Index) luaBranchTargets(f *file, r ref, loc protocol.Location) []protocol.Location {
	one := []protocol.Location{loc}
	if other := idx.luaAlternative(f, r.target, loc, idx.imported); other.URI != "" {
		return append(one, other)
	}
	dst := idx.files[protocol.FilePath(loc.URI)]
	if dst == nil || dst.lua == nil {
		return one
	}
	alt, ok := dst.lua.branches[loc.Range]
	if !ok || f == dst && alt.then.Contains(r.span.Start) || r.target.module == qualified && !alt.public {
		return one
	}
	return append(one, protocol.Location{URI: dst.uri, Range: alt.other})
}

// pairs(module.items) produces values from exactly one level of the named
// table. A literal suffix selects the same property on each exported item.
const luaEach = "\x00lua-each"

func (idx *Index) luaIteration(f *file, t binding) []protocol.Location {
	out := []protocol.Location{}
	prefix, suffix, ok := strings.Cut(t.name, luaEach)
	if !ok || !luaImported(t) || !strings.HasPrefix(suffix, ".") {
		return out
	}
	dep := idx.imported(f, t.module)
	if dep == nil || dep.lua == nil {
		return out
	}
	if table := dep.lua.exported[strings.TrimSuffix(prefix, ".")]; table.span == (protocol.Range{}) {
		return out
	}
	for key, field := range dep.exports {
		item, ok := strings.CutPrefix(key, prefix)
		if !ok || field.module != "" {
			continue
		}
		name, ok := strings.CutSuffix(item, suffix)
		if !ok || !luaMemberName(name) || dep.lua.exported[prefix+name].span == (protocol.Range{}) {
			continue
		}
		out = append(out, protocol.Location{URI: dep.uri, Range: field.span})
	}
	slices.SortFunc(out, func(a, b protocol.Location) int { return protocol.Compare(a.Range.Start, b.Range.Start) })
	return slices.Compact(out)
}
