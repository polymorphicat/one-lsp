package lexical

import (
	"bytes"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Trust only actual directive nodes, never token-like text in comments,
// strings or macro bodies. Blanking inactive bytes keeps offsets and lines
// stable for the original UTF-16 position map. There is no external CPP.
func (idx *Index) parseTree(p *ts.Parser, src []byte, lang, path string) (*ts.Tree, []byte) {
	tree := syntax.Parse(p, src)
	usesConditions := lang == "c" || lang == "cpp"
	if tree == nil || !usesConditions || !bytes.Contains(src, []byte("#")) {
		return tree, src
	}
	pp := nativeConditions{src: src, flags: idx.flagsFor(path)}
	if !pp.apply(p, tree.RootNode(), len(src)) || pp.active == nil {
		return tree, src
	}
	tree.Close()
	return syntax.Parse(p, pp.active), pp.active
}

// Request-local header replay may stop at a use to ignore later directives.
func (pp *nativeConditions) apply(p *ts.Parser, root *ts.Node, limit int) bool {
	// The C grammar may recover an unbalanced conditional across two
	// different #ifdef blocks (e.g. extern "C" { ... }). Retain only
	// directives for matching so an #endif cannot swallow live code.
	if root.HasError() {
		shape := directiveSource(pp.src, root)
		if shape == nil {
			return false
		}
		groups := syntax.Parse(p, shape)
		if groups == nil {
			return false
		}
		defer groups.Close()
		root = groups.RootNode()
	}
	for pos := 0; pos < limit; {
		next := bytes.IndexByte(pp.src[pos:limit], '#')
		if next < 0 {
			break
		}
		off := pos + next
		pos = off + 1
		if pp.active != nil && pp.active[off] != '#' {
			continue
		}
		n := root.NamedDescendantForByteRange(uint(off), uint(pos))
		if n == nil || n.StartByte() != uint(off) {
			continue
		}
		if n.Kind() == "preproc_directive" {
			n = n.Parent()
			if n == nil {
				continue
			}
		}
		switch n.Kind() {
		case "preproc_if", "preproc_ifdef":
			pp.selectBranch(n)
		case "preproc_def", "preproc_function_def", "preproc_call":
			pp.record(n)
		}
	}
	return true
}

// Preserve directive positions, line continuations and quoted values.
// Markers inside block comments, raw strings and multiline macro bodies
// are never independent directives.
func directiveSource(src []byte, root *ts.Node) []byte {
	var out []byte
	continued, directive := false, false
	offset := 0
	for line := range bytes.Lines(src) {
		text := bytes.TrimRight(line, "\r\n")
		if !continued {
			directive = false
			trim := bytes.TrimLeft(text, " \t")
			if len(trim) > 0 && trim[0] == '#' {
				off := uint(offset + len(text) - len(trim))
				n := root.NamedDescendantForByteRange(off, off+1)
				if n != nil {
					switch n.Kind() {
					case "comment", "raw_string_content", "string_content", "preproc_arg":
					default:
						directive = true
					}
				}
			}
		}
		if directive {
			if out == nil {
				out = bytes.Repeat([]byte{' '}, len(src))
				// The first directive can follow a banner or license. Preserve
				// its original row when checking which includes precede it.
				for i, c := range src[:offset] {
					if c == '\n' {
						out[i] = c
					}
				}
			}
			// A block comment starting here may end on an ordinary line
			// omitted from this projection.
			if i := bytes.LastIndex(text, []byte("/*")); i >= 0 && !bytes.Contains(text[i+2:], []byte("*/")) {
				text = text[:i]
			}
			copy(out[offset:], text)
		}
		continued = bytes.HasSuffix(text, []byte{'\\'})
		offset += len(line)
		if out != nil && line[len(line)-1] == '\n' {
			out[offset-1] = '\n'
		}
	}
	return out
}

type nativeConditions struct {
	src, active []byte
	flags       *nativeFlags
	local       map[string]macroSetting
	inherited   func(string, uint32) (macroSetting, bool)
	line        uint32
}

func (p *nativeConditions) mask(start, end uint) {
	if start >= end {
		return
	}
	if p.active == nil {
		p.active = bytes.Clone(p.src)
	}
	for i := start; i < end; i++ {
		if p.active[i] != '\r' && p.active[i] != '\n' {
			p.active[i] = ' '
		}
	}
}

// Unknown conditions retain their alternatives. A definitively false
// arm is still excluded even when another arm needs a build variable.
func (p *nativeConditions) selectBranch(group *ts.Node) {
	if group.ChildCount() < 2 {
		return
	}
	last := group.Child(group.ChildCount() - 1)
	if last == nil || last.Kind() != "#endif" || last.IsMissing() {
		return
	}
	p.line = uint32(group.StartPosition().Row)
	unknown := false
	for arm := group; arm != nil; arm = arm.ChildByFieldName("alternative") {
		cond := arm.ChildByFieldName("condition")
		decision := ppYes
		switch {
		case cond != nil:
			decision = p.expression(cond, 0)
		case arm.Kind() == "preproc_else":
			cond = arm.Child(0)
		default:
			cond = arm.ChildByFieldName("name")
			decision = p.defined(cond)
			if op := arm.Child(0); op != nil && strings.HasSuffix(op.Utf8Text(p.src), "ndef") {
				decision = -decision
			}
		}
		if cond == nil || cond.IsMissing() || cond.HasError() {
			return
		}
		end := last.StartByte()
		if next := arm.ChildByFieldName("alternative"); next != nil {
			end = next.StartByte()
		}
		if cond.EndByte() >= end {
			return
		}
		nl := bytes.IndexByte(p.src[cond.EndByte():end], '\n')
		if nl < 0 {
			return
		}
		start := cond.EndByte() + uint(nl) + 1
		switch decision {
		case ppUnknown:
			unknown = true
		case ppNo:
			p.mask(start, end)
		case ppYes:
			if unknown {
				p.mask(end, last.StartByte())
			} else {
				p.mask(group.StartByte(), start)
				p.mask(end, group.EndByte())
			}
			return
		}
	}
	if !unknown {
		p.mask(group.StartByte(), group.EndByte())
	}
}

type ppTruth int8

const (
	ppNo      ppTruth = -1
	ppUnknown ppTruth = 0
	ppYes     ppTruth = 1
)

// Ordinary include guards protect a header from a second expansion.
// A different #ifndef can instead hide a declaration at build time.
func headerGuard(n *ts.Node, src []byte) bool {
	if n.ChildByFieldName("alternative") != nil {
		return false
	}
	condition := n.ChildByFieldName("name")
	id := condition
	if n.Kind() == "preproc_if" {
		condition = n.ChildByFieldName("condition")
		if condition == nil || condition.Kind() != "unary_expression" || condition.Child(0) == nil || condition.Child(0).Kind() != "!" {
			return false
		}
		arg := condition.ChildByFieldName("argument")
		if arg == nil || arg.Kind() != "preproc_defined" || arg.NamedChildCount() != 1 {
			return false
		}
		id = arg.NamedChild(0)
	} else if n.Child(0) == nil || !strings.HasSuffix(n.Child(0).Utf8Text(src), "ifndef") {
		return false
	}
	if id == nil {
		return false
	}
	next := condition.NextNamedSibling()
	for next != nil && next.Kind() == "comment" {
		next = next.NextNamedSibling()
	}
	if next == nil || next.Kind() != "preproc_def" {
		return false
	}
	name := next.ChildByFieldName("name")
	return name != nil && name.Utf8Text(src) == id.Utf8Text(src)
}

func unknownNativeCondition(n *ts.Node, src, active []byte) bool {
	for parent := n.Parent(); parent != nil; parent = parent.Parent() {
		if parent.Kind() != "preproc_if" && parent.Kind() != "preproc_ifdef" {
			continue
		}
		if active != nil && active[parent.StartByte()] != '#' {
			continue
		}
		if !headerGuard(parent, src) {
			return true
		}
	}
	return false
}

// Apply directives in source order. A possible rewrite inside an
// unresolved arm invalidates the earlier command-line value.
func (p *nativeConditions) record(n *ts.Node) {
	var name string
	var setting macroSetting
	if n.Kind() == "preproc_call" {
		op, arg := n.ChildByFieldName("directive"), n.ChildByFieldName("argument")
		if op == nil || arg == nil || strings.TrimSpace(strings.TrimPrefix(op.Utf8Text(p.src), "#")) != "undef" {
			return
		}
		match := singleIdentifier.FindStringSubmatch(arg.Utf8Text(p.src))
		if match == nil {
			return
		}
		name = match[1]
	} else {
		id := n.ChildByFieldName("name")
		if id == nil {
			return
		}
		name = id.Utf8Text(p.src)
		setting.defined = true
		if n.Kind() == "preproc_function_def" {
			// Retain definedness even when this is not a supported predicate.
			setting.parameter = "*"
			if params := n.ChildByFieldName("parameters"); params != nil && !params.HasError() && params.ChildCount() == 3 && params.Child(1).Kind() == "identifier" {
				setting.parameter = params.Child(1).Utf8Text(p.src)
			}
		}
		if body := n.ChildByFieldName("value"); body != nil && body.EndByte()-body.StartByte() <= 128 {
			setting.value = body.Utf8Text(p.src)
		}
	}
	if p.local == nil {
		p.local = map[string]macroSetting{}
	}
	setting.unknown = unknownNativeCondition(n, p.src, p.active)
	p.local[name] = setting
}

// A missing flag is unknown, as a generated or system header can define it.
func (p *nativeConditions) macro(name string) (macroSetting, bool) {
	if v, ok := p.local[name]; ok {
		return v, !v.unknown
	}
	if p.inherited != nil {
		return p.inherited(name, p.line)
	}
	if p.flags == nil {
		return macroSetting{}, false
	}
	v, ok := p.flags.macros[name]
	return v, ok
}

func (p *nativeConditions) defined(id *ts.Node) ppTruth {
	if id == nil || id.Kind() != "identifier" {
		return ppUnknown
	}
	value, known := p.macro(id.Utf8Text(p.src))
	if !known {
		return ppUnknown
	}
	if value.defined {
		return ppYes
	}
	return ppNo
}

func (p *nativeConditions) expression(n *ts.Node, depth int) ppTruth {
	if n == nil || depth > 32 || n.HasError() {
		return ppUnknown
	}
	switch n.Kind() {
	case "parenthesized_expression":
		if n.NamedChildCount() == 1 {
			return p.expression(n.NamedChild(0), depth+1)
		}
	case "number_literal", "identifier", "call_expression":
		value, ok := p.integer(n, depth)
		if ok {
			return ppBool(value != 0)
		}
	case "preproc_defined":
		if n.NamedChildCount() == 1 {
			return p.defined(n.NamedChild(0))
		}
	case "unary_expression":
		if op := n.ChildByFieldName("operator"); op != nil && op.Kind() == "!" {
			return -p.expression(n.ChildByFieldName("argument"), depth+1)
		}
	case "binary_expression":
		op := n.ChildByFieldName("operator")
		if op == nil {
			return ppUnknown
		}
		if op.Kind() != "&&" && op.Kind() != "||" {
			return p.compare(n, op.Kind(), depth)
		}
		left := p.expression(n.ChildByFieldName("left"), depth+1)
		right := p.expression(n.ChildByFieldName("right"), depth+1)
		if op.Kind() == "&&" {
			return min(left, right)
		}
		return max(left, right)
	}
	return ppUnknown
}
