package lexical

import (
	"iter"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Only the module, its explicit import edges and source ranges survive the scan.
// Each qualifier has its own scope, separate from expression variables.
type haskellScan struct {
	*builder
	home   string
	public map[string]bool
	from   map[string]*haskellImports
}

func haskellChildren(n *ts.Node) iter.Seq[*ts.Node] {
	return func(yield func(*ts.Node) bool) {
		if n == nil {
			return
		}
		for i, size := uint(0), n.NamedChildCount(); i < size; i++ {
			child := n.NamedChild(i)
			if !child.IsMissing() && !child.IsExtra() && !child.IsError() && !yield(child) {
				return
			}
		}
	}
}

func haskellChild(n *ts.Node, kind string) *ts.Node {
	for i, size := uint(0), n.ChildCount(); i < size; i++ {
		if child := n.Child(i); child.Kind() == kind {
			return child
		}
	}
	return nil
}

func (b *builder) scanHaskell(root *ts.Node) {
	h := haskellScan{builder: b, from: make(map[string]*haskellImports)}
	var exports *ts.Node
	if header := haskellChild(root, "header"); header != nil && !header.HasError() {
		if name := header.ChildByFieldName("module"); name != nil {
			h.home = b.text(name)
			// A matching filename alone does not prove the module's identity.
			b.defineKey(name, b.top, 2, h.home+".", h.home+".")
		}
		exports = header.ChildByFieldName("exports")
		if exports != nil {
			h.public = make(map[string]bool)
			for item := range haskellChildren(exports) {
				if id := item.ChildByFieldName("variable"); id != nil {
					h.public[b.text(id)] = true
				}
			}
		}
	}
	for n := range haskellChildren(root.ChildByFieldName("imports")) {
		if n.Kind() == "import" {
			h.addImport(n)
		}
	}
	if imports := h.from[""]; imports != nil {
		b.top.parent = &imports.scope
	}
	h.group(root.ChildByFieldName("declarations"), b.top)
	for item := range haskellChildren(exports) {
		if id := item.ChildByFieldName("variable"); id != nil {
			if target, ok := b.top.names[b.text(id)]; ok {
				b.reference(id, target)
			}
		}
	}
}

// Tags on local declaration references distinguish a signature from the
// equations of its binding without keeping a second index or a syntax tree.
const (
	haskellSignature = "\x00sig"
	haskellEquation  = "\x00eq"
)

func (h *haskellScan) declare(id *ts.Node, s *scope, kind int, tag string) {
	key := h.text(id)
	span := h.span(id)
	target := binding{span: span}
	if _, duplicate := s.names[key]; duplicate {
		target = binding{module: ambiguous}
	}
	h.declareBinding(s, key, span, target)
	if s == h.top {
		h.outline = append(h.outline, symbol{key, kind, span})
		if h.home != "" && (h.public == nil || h.public[key]) {
			h.exports[h.home+"."+key] = target
		}
	}
	target.name = tag
	h.reference(id, target)
}

// Point-free definitions have no parameter list. A function type or a
// literal lambda is direct evidence that the binding implements a function.
func haskellFunctionType(n *ts.Node) bool {
	for n != nil {
		switch n.Kind() {
		case "function":
			return true
		case "parens", "forall", "context":
			n = n.ChildByFieldName("type")
		default:
			return false
		}
	}
	return false
}

func haskellLambda(decl *ts.Node) bool {
	match := decl.ChildByFieldName("match")
	if match == nil {
		return false
	}
	for n := match.ChildByFieldName("expression"); n != nil; n = n.ChildByFieldName("expression") {
		switch n.Kind() {
		case "lambda", "lambda_case", "lambda_cases":
			return true
		case "signature", "parens":
		default:
			return false
		}
	}
	return false
}

func haskellSignatureNames(decl *ts.Node) iter.Seq[*ts.Node] {
	// For a grouped signature the grammar also exposes the first item
	// through "name". Visit either the list or the single name once.
	if names := decl.ChildByFieldName("names"); names != nil {
		return haskellChildren(names)
	}
	return func(yield func(*ts.Node) bool) {
		if id := decl.ChildByFieldName("name"); id != nil && !id.IsMissing() {
			yield(id)
		}
	}
}

// A declaration group is recursive. Install every left-hand side before
// visiting any right-hand side, including mutually recursive local functions.
func (h *haskellScan) group(n *ts.Node, s *scope) {
	var functions map[string]bool
	for decl := range haskellChildren(n) {
		if decl.Kind() != "signature" || !haskellFunctionType(decl.ChildByFieldName("type")) {
			continue
		}
		if functions == nil {
			functions = make(map[string]bool)
		}
		for id := range haskellSignatureNames(decl) {
			functions[h.text(id)] = true
		}
	}
	var previous string
	var arity uint
	for decl := range haskellChildren(n) {
		key := ""
		switch decl.Kind() {
		case "function", "bind":
			id := decl.ChildByFieldName("name")
			if id == nil {
				h.pattern(decl.ChildByFieldName("pattern"), s)
				break
			}
			if id.Kind() != "variable" || id.IsMissing() {
				break
			}
			if args := decl.ChildByFieldName("patterns"); args != nil {
				key = h.text(id)
				if previous == key && arity == args.NamedChildCount() {
					target := s.names[key]
					target.name = haskellEquation
					h.reference(id, target)
					break
				}
				arity = args.NamedChildCount()
				h.declare(id, s, 12, haskellEquation)
			} else if functions[h.text(id)] || haskellLambda(decl) {
				h.declare(id, s, 12, haskellEquation)
			} else {
				h.declare(id, s, 13, "")
			}
		}
		previous = key
	}
	for decl := range haskellChildren(n) {
		switch decl.Kind() {
		case "signature":
			for id := range haskellSignatureNames(decl) {
				h.signature(id, s)
			}
		case "function", "bind":
			h.clause(decl, s)
		case "instance":
			if !decl.HasError() && s == h.top {
				h.instance(decl.ChildByFieldName("declarations"), s)
			}
		}
	}
}

// An instance method is an implementation site, not a new module
// binding. A call (even inside this instance) is dispatched by type.
// Never infer its target from a matching method name alone.
func (h *haskellScan) instance(declarations *ts.Node, outer *scope) {
	methods := &scope{}
	body := &scope{parent: outer}
	for decl := range haskellChildren(declarations) {
		if decl.Kind() != "function" && decl.Kind() != "bind" {
			continue
		}
		id := decl.ChildByFieldName("name")
		if id == nil || id.Kind() != "variable" || id.IsMissing() {
			continue
		}
		key := h.text(id)
		if t, ok := methods.names[key]; ok {
			t.name = haskellEquation
			h.reference(id, t)
		} else {
			h.declare(id, methods, 12, haskellEquation)
			body.put(key, binding{module: ambiguous})
		}
	}
	for decl := range haskellChildren(declarations) {
		switch decl.Kind() {
		case "function", "bind":
			h.clause(decl, body)
		case "signature":
			for id := range haskellSignatureNames(decl) {
				h.signature(id, methods)
			}
		}
	}
}

func (h *haskellScan) signature(id *ts.Node, s *scope) {
	// A signature cannot declare an imported value or an outer variable.
	if target, ok := s.names[h.text(id)]; ok && target.module == "" {
		target.name = haskellSignature
		h.reference(id, target)
	}
}

func (h *haskellScan) pattern(n *ts.Node, s *scope) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "variable":
		h.declare(n, s, 13, "")
	case "signature", "view_pattern":
		h.pattern(n.ChildByFieldName("pattern"), s)
	case "field_pattern":
		if value := n.ChildByFieldName("pattern"); value != nil {
			h.pattern(value, s)
		} else if field := n.ChildByFieldName("field"); field != nil && field.Kind() == "field_name" {
			h.pattern(field.NamedChild(0), s)
		} else {
			// A record wildcard may bind any of the record's fields.
			s.put(haskellWildcard, binding{module: ambiguous})
		}
	case "patterns", "apply", "parens", "tuple", "list", "infix", "as", "record", "strict", "irrefutable", "unboxed_tuple", "unboxed_sum":
		for child := range haskellChildren(n) {
			h.pattern(child, s)
		}
	}
}

func (h *haskellScan) clause(n *ts.Node, parent *scope) {
	s := &scope{parent: parent}
	if n.Kind() == "alternative" {
		h.pattern(n.ChildByFieldName("pattern"), s)
	}
	if args := n.ChildByFieldName("patterns"); args != nil {
		h.pattern(args, s)
	} else if n.Kind() == "function" {
		// An unsupported operator head may bind parameters of its own.
		return
	}
	if binds := n.ChildByFieldName("binds"); binds != nil {
		s = &scope{parent: s}
		h.group(binds, s)
	}
	for child := range haskellChildren(n) {
		if child.Kind() == "match" {
			h.expr(child, s)
		}
	}
}

// A generator's input sees the old binding. Its pattern is visible only to
// later guards, statements or qualifiers and the result expression.
func (h *haskellScan) sequence(n *ts.Node, s *scope) *scope {
	for step := range haskellChildren(n) {
		switch step.Kind() {
		case "bind", "generator", "pattern_guard":
			h.expr(step.ChildByFieldName("expression"), s)
			s = &scope{parent: s}
			h.pattern(step.ChildByFieldName("pattern"), s)
		case "let":
			s = &scope{parent: s}
			h.group(step.ChildByFieldName("binds"), s)
		case "rec", "group", "transform":
			return nil
		default:
			h.expr(step, s)
		}
	}
	return s
}

func (h *haskellScan) expr(n *ts.Node, s *scope) {
	if n == nil || s == nil || n.IsError() {
		return
	}
	switch n.Kind() {
	case "variable":
		h.read(n, s, "")
	case "qualified":
		owner := strings.TrimSuffix(h.text(n.ChildByFieldName("module")), ".")
		if id := n.ChildByFieldName("id"); owner != "" && id != nil && id.Kind() == "variable" {
			h.read(id, s, owner)
		}
	case "lambda":
		s = &scope{parent: s}
		h.pattern(n.ChildByFieldName("patterns"), s)
		h.expr(n.ChildByFieldName("expression"), s)
	case "let_in":
		s = &scope{parent: s}
		h.group(n.ChildByFieldName("binds"), s)
		h.expr(n.ChildByFieldName("expression"), s)
	case "alternative":
		h.clause(n, s)
	case "match":
		s = h.sequence(n.ChildByFieldName("guards"), s)
		h.expr(n.ChildByFieldName("expression"), s)
	case "do":
		if haskellChild(n, "mdo") == nil {
			h.sequence(n, s)
		}
	case "list_comprehension":
		// Parallel comprehensions have several independent qualifier groups.
		if n.NamedChildCount() == 2 {
			s = h.sequence(n.ChildByFieldName("qualifiers"), s)
			h.expr(n.ChildByFieldName("expression"), s)
		}
	case "signature", "field_update", "projection":
		h.expr(n.ChildByFieldName("expression"), s)
	case "apply", "arithmetic_sequence", "boolean", "case", "alternatives", "conditional", "exp", "infix", "infix_id", "lambda_case", "lambda_cases", "left_section", "list", "multi_way_if", "negation", "parens", "record", "right_section", "tuple", "unboxed_sum", "unboxed_tuple":
		for child := range haskellChildren(n) {
			h.expr(child, s)
		}
	}
}

func (idx *Index) HaskellDeclaration(uri string, at protocol.Position) []protocol.Location {
	defs := idx.Definition(uri, at)
	if len(defs) == 1 {
		for _, r := range idx.files[protocol.FilePath(defs[0].URI)].refs {
			if r.target.name == haskellSignature && r.target.span == defs[0].Range {
				return []protocol.Location{{URI: defs[0].URI, Range: r.span}}
			}
		}
	}
	return defs
}

func (idx *Index) HaskellImplementation(uri string, at protocol.Position) []protocol.Location {
	defs := idx.Definition(uri, at)
	var out []protocol.Location
	if len(defs) == 1 {
		for _, r := range idx.files[protocol.FilePath(defs[0].URI)].refs {
			if r.target.name == haskellEquation && r.target.span == defs[0].Range {
				out = append(out, protocol.Location{URI: defs[0].URI, Range: r.span})
			}
		}
	}
	return out
}
