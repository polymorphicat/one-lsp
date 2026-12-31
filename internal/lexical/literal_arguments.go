package lexical

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Keep the names in the defining file. Edits to that file can change the
// binding of an unchanged call, including a call restored from disk.
type callSignature struct {
	parameters, names []string
	required          int // number of leading parameters without defaults
}

const maxCallArgs = 128

type literalArguments []literalArgument

type literalArgument struct {
	method, span protocol.Range
	kind, name   string
	index, arity int
}

func (b *builder) literalArguments(fn, args *ts.Node, list literalArguments) literalArguments {
	return b.collectArguments(fn, args, list, nil)
}

func (b *builder) collectArguments(fn, args *ts.Node, list literalArguments, local *scope) literalArguments {
	start, arity := len(list), 0
	named, literal := false, false
	method := b.span(fn)
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		if arg.Kind() != "argument" || arity >= maxCallArgs {
			return list[:start]
		}
		label := arg.ChildByFieldName("name")
		value := argumentExpression(arg, label)
		kind := ""
		if local != nil {
			kind = b.csArgumentKind(arg, value, local)
			if value == nil && kind != "" {
				value = arg
			}
		}
		if value == nil || named && label == nil {
			return list[:start]
		}
		named = label != nil
		if kind == "" {
			kind = argumentKind(value)
		}
		arity++
		// A dynamic named argument still occupies a parameter. Positional
		// ones can be reconstructed from the arity of the call.
		if kind == "" && !named {
			continue
		}
		literal = literal || kind != ""
		list = append(list, literalArgument{method: method, span: b.span(value), name: strings.TrimPrefix(b.text(label), "@"), kind: kind, index: arity - 1})
	}
	if !literal && b.cs == nil {
		return list[:start]
	}
	for i := start; i < len(list); i++ {
		list[i].arity = arity
	}
	return list
}

func argumentExpression(arg, label *ts.Node) *ts.Node {
	var value *ts.Node
	for i := uint(0); i < arg.ChildCount(); i++ {
		child := arg.Child(i)
		if child.IsExtra() || child.Kind() == ":" || label != nil && child.Id() == label.Id() {
			continue
		}
		if value != nil || !child.IsNamed() || child.Kind() == "variadic_unpacking" {
			return nil
		}
		value = child
	}
	return value
}

func argumentKind(value *ts.Node) string {
	switch value.Kind() {
	case "string", "encapsed_string", "string_literal", "verbatim_string_literal", "raw_string_literal":
		return "string"
	case "integer", "integer_literal":
		return "integer"
	case "float":
		return "float"
	case "boolean", "boolean_literal":
		return "bool"
	case "null":
		return "null" // PHP
	}
	return ""
}

func (args literalArguments) calls(yield func(literalArguments) bool) {
	for len(args) > 0 {
		end := 1
		for end < len(args) && args[end].method == args[0].method {
			end++
		}
		if !yield(args[:end]) {
			return
		}
		args = args[end:]
	}
}

// Reject the whole call when any label is ambiguous or a required slot
// is missing. The result is local to this query, never persisted.
func (sig callSignature) bind(call literalArguments) (slots [maxCallArgs]uint8, ok bool) {
	count := len(sig.parameters)
	if count > maxCallArgs || len(sig.names) != count || len(call) == 0 || len(call) > count || sig.required < 0 || sig.required > count {
		return slots, false
	}
	arity := call[0].arity
	if arity < len(call) || arity > count || arity < sig.required {
		return slots, false
	}
	positional := arity
	for _, arg := range call {
		if arg.name != "" {
			positional--
		}
	}
	var used [maxCallArgs]bool
	for i, arg := range call {
		slot := arg.index
		if arg.name != "" {
			slot = slices.Index(sig.names, arg.name)
			if slot < positional {
				return slots, false
			}
		} else if slot < 0 || slot >= positional {
			return slots, false
		}
		if used[slot] {
			return slots, false
		}
		used[slot], slots[i] = true, uint8(slot)
	}
	for i := positional; i < sig.required; i++ {
		if !used[i] {
			return slots, false
		}
	}
	return slots, true
}

func (sig callSignature) save(e *indexcache.Encoder) {
	e.Strings(sig.parameters)
	e.Strings(sig.names)
	e.Int(sig.required)
}

func restoreCallSignature(d *indexcache.Decoder) callSignature {
	return callSignature{parameters: d.Strings(), names: d.Strings(), required: d.Int()}
}

func (idx *Index) LiteralCallInputs(path string) (names []string, includes bool) {
	f := idx.files[path]
	if f == nil || f.partial {
		return nil, false
	}
	var args literalArguments
	switch {
	case f.cs != nil:
		args = f.cs.literals
	case f.php != nil:
		args = f.php.literals
	}
	if len(args) == 0 {
		return nil, false
	}
	marked := map[protocol.Range]bool{}
	for _, arg := range args {
		if arg.kind != "" && !strings.HasPrefix(arg.kind, "\x00") {
			marked[arg.method] = true
		}
	}
	seen := map[string]bool{}
	for _, r := range f.refs {
		if !marked[r.span] {
			continue
		}
		if r.target.module != qualified {
			includes = includes || r.target.module == included
			continue
		}
		if f.php != nil && strings.HasPrefix(r.target.name, phpInstance) {
			continue // PHPMethodInputs follows the typed receiver instead.
		}
		seen[lookupName(f.lang, r.target.name)] = true
		if f.cs != nil {
			f.csMemberInputs(r, seen)
		}
	}
	for name := range seen {
		names = append(names, name)
	}
	return names, includes
}

func (args literalArguments) save(e *indexcache.Encoder) {
	e.Count(len(args))
	for _, l := range args {
		e.Range(l.method)
		e.Range(l.span)
		e.Text(l.kind)
		e.Text(l.name)
		e.Int(l.index)
		e.Int(l.arity)
	}
}

func restoreLiterals(d *indexcache.Decoder) literalArguments {
	var args literalArguments
	for range d.Count(12) {
		args = append(args, literalArgument{method: d.Range(), span: d.Range(), kind: d.Text(), name: d.Text(), index: d.Int(), arity: d.Int()})
	}
	return args
}
