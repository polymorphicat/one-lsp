package lexical

import (
	"bytes"
	"context"
	"crypto/sha256"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Completion alone may use intact declarations from a recovering tree.
// Keep these trees out of the stricter overload and rename model.
type cppCompletion struct {
	nativeLookup
	ctx         context.Context
	units       []*cppUnit
	annotations map[string]cppAnnotation
	blocked     map[string]bool
	hints       *cppProjection
	arm         *cppCompletionArm
	budget      int
}

func (idx *Index) CPPComplete(ctx context.Context, uri string, at protocol.Position, read func(string) []byte, last *NativeCompletionCache) ([]protocol.Completion, bool) {
	path := protocol.FilePath(uri)
	f := idx.files[path]
	if f == nil || f.lang != "cpp" {
		return nil, false
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, true
	}
	src := read(path)
	prefix, end, ok := protocol.CompletionPrefix(string(src), at)
	if !ok {
		return nil, false
	}
	before := bytes.TrimRight(src[:end-len(prefix)], " \t")
	if !bytes.HasSuffix(before, []byte(".")) && !bytes.HasSuffix(before, []byte("->")) {
		return nil, false
	}
	start := end - len(prefix)
	// A placeholder also repairs a bare trigger such as object. or p->.
	src = append(append(bytes.Clone(src[:start]), '_'), src[end:]...)
	q := cppCompletion{
		nativeLookup: nativeLookup{Index: idx, edges: map[*file][]*file{}},
		ctx:          ctx,
		annotations:  map[string]cppAnnotation{},
		blocked:      map[string]bool{},
		budget:       64,
	}
	cache := NativeCompletionCache{offset: start}
	defer q.close()
	size := 0
	seen := map[*file]bool{f: true}
	headers := []*file{f}
	for i := 0; i < len(headers); i++ {
		h := headers[i]
		if ctx != nil && ctx.Err() != nil {
			return nil, true
		}
		data := src
		if h != f {
			data = read(protocol.FilePath(h.uri))
		}
		size += len(data)
		if data == nil || size > 4<<20 {
			return nil, true
		}
		u := &cppUnit{file: h, src: data}
		q.units = append(q.units, u)
		cache.inputs = append(cache.inputs, nativeInput{h.uri, sha256.Sum256(data)})
		limit := len(h.imports)
		if h == f {
			limit = h.visibleImports(at)
		}
		for _, dep := range q.selectedIncludes(h, limit, true) {
			if !seen[dep] {
				if len(headers) >= 96 {
					return nil, true
				}
				headers = append(headers, dep)
				seen[dep] = true
			}
		}
	}
	if last.matches(&cache) {
		return last.filter(prefix), true
	}
	q.collectAnnotations()
	u := q.units[0]
	root := q.parse(u)
	if root == nil {
		return nil, true
	}
	id := root.NamedDescendantForByteRange(uint(start), uint(start+1))
	if id == nil || id.Kind() != "field_identifier" {
		return nil, true
	}
	if unknownNativeCondition(id, u.src, nil) {
		id = q.inEditedArm(u, id)
		if id == nil || id.Kind() != "field_identifier" || unknownNativeCondition(id, u.src, nil) {
			return nil, true
		}
	}
	if id.Parent() == nil || id.Parent().Kind() != "field_expression" {
		return nil, true
	}
	items := suggestions{seen: map[string]bool{}}
	q.members(q.owner(u, id.Parent()), func(name, owner, _ string, kind int) {
		items.add(name, owner, kind)
	})
	cache.members = items.list
	last.remember(ctx, cache)
	return cache.filter(prefix), true
}

func cppWord(c byte) bool {
	return c == '_' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

func (q *cppCompletion) mask(u *cppUnit) []byte {
	out := bytes.Clone(u.src)
	// Do not let an annotation leak backwards or across sibling headers.
	var headers []*file
	visible := -1
	var row uint32
	for line := range bytes.Lines(out) {
		pos := protocol.Position{Line: row}
		row++
		if bytes.HasPrefix(bytes.TrimLeft(line, " \t"), []byte("#")) {
			continue
		}
		for i := 0; i < len(line); {
			if !cppWord(line[i]) {
				i++
				continue
			}
			start := i
			for i < len(line) && cppWord(line[i]) {
				i++
			}
			m, ok := q.annotations[string(line[start:i])]
			if !ok || m.namespace && !singleIdentifier.Match(bytes.TrimSuffix(line, []byte{'\n'})) {
				continue
			}
			if m.owner.uri == u.uri {
				if m.line >= pos.Line {
					continue
				}
			} else {
				if n := u.visibleImports(pos); n != visible {
					visible = n
					headers = q.walkHeaders(u.file, n, true)
				}
				if !slices.Contains(headers, m.owner) {
					continue
				}
			}
			for j := start; j < i; j++ {
				line[j] = ' '
			}
		}
	}
	return out
}

func (q *cppCompletion) parse(u *cppUnit) *ts.Node {
	if u.tree == nil {
		if q.ctx != nil && q.ctx.Err() != nil {
			return nil
		}
		p := ts.NewParser()
		defer p.Close()
		if p.SetLanguage(Grammar("unit.cpp")) != nil {
			return nil
		}
		src := u.src
		u.pos = syntax.Positions(u.src)
		if q.hints != nil {
			src = q.hints.project(u)
			// The parser can mistake a leading attribute for the type,
			// leaving the declarator outside the original scope. Rebuild
			// only this request's caller bindings from the repaired text.
			if u.file == q.hints.files[0] && u.partial && !bytes.Equal(src, u.src) && cppVariablePrefix.Match(u.src) {
				q.cppRescan(u, src)
				q.hints.files[0] = u.file
				q.hints.sources[u.file] = u.src
			}
		} else if len(q.annotations) > 0 {
			src = q.mask(u)
		}
		tree, active := q.parseTree(p, src, "cpp", protocol.FilePath(u.file.uri))
		if tree != nil && q.hints != nil && tree.RootNode().HasError() {
			if projected := cppNullableAliases(p, tree.RootNode(), active); projected != nil {
				tree.Close()
				active = projected
				tree = syntax.Parse(p, active)
			}
		}
		if tree != nil && q.arm != nil {
			if projected := q.arm.projectHeader(u.file, tree.RootNode(), active); projected != nil {
				tree.Close()
				active = projected
				tree = syntax.Parse(p, active)
			}
		}
		u.tree = tree
		if u.tree == nil {
			return nil
		}
		if tree.RootNode().HasError() && len(u.nativeEvents) > 0 {
			if repaired := nativeNamespaceSource(tree.RootNode(), active, nil); repaired != nil {
				if retry := retryNativeTree(p, tree, repaired); retry != nil {
					tree.Close()
					u.tree = retry
				}
			}
		}
	}
	return u.tree.RootNode()
}

func (q *cppCompletion) owner(u *cppUnit, n *ts.Node) string {
	return cppReceiver(q.receiver(u, n.ChildByFieldName("argument")), u.text(n.ChildByFieldName("operator")))
}

func (q *cppCompletion) receiver(u *cppUnit, n *ts.Node) string {
	q.budget--
	if n == nil || q.budget < 0 {
		return ""
	}
	switch n.Kind() {
	case "parenthesized_expression":
		return q.receiver(u, n.NamedChild(0))
	case "identifier":
		return q.receiverVariable(u, n, true)
	case "compound_literal_expression":
		return u.text(n.ChildByFieldName("type"))
	case "call_expression":
		fn := n.ChildByFieldName("function")
		if fn == nil {
			return ""
		}
		switch fn.Kind() {
		case "identifier", "qualified_identifier", "template_function", "type_identifier":
			return u.text(fn)
		case "field_expression":
			return q.memberType(u, fn, 2)
		}
	case "field_expression":
		return q.memberType(u, n, 5)
	}
	return ""
}

// Overloads with distinct return types cannot drive a further chain.
func (q *cppCompletion) memberType(u *cppUnit, n *ts.Node, want int) string {
	field := u.text(n.ChildByFieldName("field"))
	result, found := "", false
	q.members(q.owner(u, n), func(name, owner, typ string, kind int) {
		if field != name || kind != want {
			return
		}
		if found && result != typ {
			typ = ""
		}
		found, result = true, typ
	})
	return result
}

func (q *cppCompletion) close() {
	for _, u := range q.units {
		if u.tree != nil {
			u.tree.Close()
		}
	}
}

func (u *cppUnit) receiverDeclaration(n *ts.Node) (*ts.Node, *ts.Node) {
	r, ok := u.refAt(u.pos(int(n.StartByte())))
	if !ok || r.target.module != "" {
		return nil, nil
	}
	off, ok := protocol.Offset(string(u.src), r.target.span.Start)
	if !ok || off >= int(n.StartByte()) {
		return nil, nil
	}
	id := u.tree.RootNode().NamedDescendantForByteRange(uint(off), uint(off+1))
	if id == nil || u.text(id) != u.text(n) {
		return nil, nil
	}
	for d := id; d.Parent() != nil; d = d.Parent() {
		switch parent := d.Parent(); parent.Kind() {
		case "declaration", "parameter_declaration":
			return parent, d
		case "pointer_declarator", "init_declarator", "reference_declarator":
		default:
			return nil, nil
		}
	}
	return nil, nil
}

func (q *cppCompletion) receiverVariable(u *cppUnit, n *ts.Node, infer bool) string {
	parent, d := u.receiverDeclaration(n)
	if parent == nil {
		return ""
	}
	t := u.receiverType(parent, d)
	if t == "auto" {
		if !infer {
			return ""
		}
		t = q.receiver(u, d.ChildByFieldName("value"))
	}
	if u.qualifier(parent, "volatile") {
		return ""
	}
	if t != "" && u.qualifier(parent, "const") && !strings.HasPrefix(t, "const ") {
		t = "const " + t
	}
	return t
}
