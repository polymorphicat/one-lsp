package lexical

import (
	"context"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A pending scalar check is deliberately source-local. An edit in a callee
// buffer changes the next diagnostic response without reparsing the caller.
type dartCheck struct {
	target     protocol.Range
	assignment bool
	args       []dartArg
}
type dartArg struct {
	span      protocol.Range
	name, got string
}

func (d *dartScanner) call(callee, args *ts.Node, s *scope, root, path string) {
	// A super initializer may also receive implicit super-parameters.
	// Its written argument count alone cannot prove an arity mismatch.
	if callee.Kind() == "super" || callee.Kind() == "this" {
		return
	}
	check := dartCheck{target: d.span(callee)}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.IsExtra() {
			continue
		}
		value := arg.NamedChild(0)
		item := dartArg{span: d.span(arg)}
		if arg.Kind() == "named_argument" {
			id := dartChild(value, "identifier")
			if id == nil {
				continue
			}
			item.name = d.text(id)
			d.use(id, s, root, path+dartParameter+item.name)
			value = dartNext(value)
		}
		if arg.Kind() == "argument" && value != nil && value.Kind() == "function_expression" && dartNext(value) == nil {
			d.bindCallback(value, path, len(check.args))
		}
		item.got = dartLiteral(value)
		if item.got != "" {
			item.span = d.span(value)
		}
		check.args = append(check.args, item)
	}
	d.dart.checks = append(d.dart.checks, check)
}

func (d *dartScanner) checkResult(n *ts.Node) {
	if d.result != "" {
		d.checkScalar(n.NamedChild(0), d.result, "return")
	}
}
func (d *dartScanner) assignment(n *ts.Node) {
	left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
	got := dartLiteral(right)
	if got == "" || left == nil || left.NamedChildCount() != 1 {
		return
	}
	if op := left.NextSibling(); op == nil || op.Kind() != "=" {
		return
	}
	id := left.NamedChild(0)
	if id.Kind() == "identifier" {
		d.dart.checks = append(d.dart.checks, dartCheck{target: d.span(id), assignment: true, args: []dartArg{{span: d.span(right), got: got}}})
	}
}

func dartLiteral(n *ts.Node) string {
	if n == nil || dartNext(n) != nil {
		return ""
	}
	switch n.Kind() {
	case "decimal_integer_literal", "hex_integer_literal":
		return "int"
	case "decimal_floating_point_literal":
		return "double"
	case "string_literal":
		return "String"
	case "true", "false":
		return "bool"
	case "null_literal":
		return "Null"
	case "unary_expression":
		if n.NamedChildCount() == 2 && dartChild(n.NamedChild(0), "minus_operator") != nil {
			return dartLiteral(n.NamedChild(1))
		}
	}
	return ""
}
func (d *dartScanner) checkScalar(value *ts.Node, want, kind string) {
	if d.partial || len(d.problems) >= 50 {
		return
	}
	if got := dartLiteral(value); got != "" {
		if diagnostic, ok := dartMismatch(d.span(value), kind, want, got); ok {
			d.problems = append(d.problems, diagnostic)
		}
	}
}

func dartMismatch(span protocol.Range, kind, want, got string) (protocol.Diagnostic, bool) {
	if got == "" {
		return protocol.Diagnostic{}, false
	}
	want = strings.TrimPrefix(want, "?.")
	base := strings.TrimSuffix(want, "?")
	if got == base || got == "Null" && base != want || got == "int" && base == "double" || base == "num" && (got == "int" || got == "double") {
		return protocol.Diagnostic{}, false
	}
	switch base {
	case "String", "int", "double", "bool", "num":
		return protocol.Diagnostic{Range: span, Severity: 1, Code: "dart." + kind, Source: "one-lsp", Message: "A value of type '" + got + "' cannot be assigned to '" + want + "'."}, true
	}
	return protocol.Diagnostic{}, false
}

func (idx *Index) DartTypeProblems(ctx context.Context, uri string) []protocol.Diagnostic {
	f := idx.files[protocol.FilePath(uri)]
	if f == nil || f.dart == nil {
		return nil
	}
	items := append([]protocol.Diagnostic(nil), f.problems...)
	imported := cacheDartModules(idx.imported)
	for _, check := range f.dart.checks {
		if ctx.Err() != nil || len(items) >= 128 {
			break
		}
		r, ok := f.refAt(check.target.Start)
		if !ok {
			continue
		}
		callee := newDartLookup(imported).resolve(f, r.target)
		if callee.file == nil || callee.file.partial {
			continue
		}
		if check.assignment {
			if len(check.args) == 1 {
				value := check.args[0]
				if item, ok := dartMismatch(value.span, "assignment", callee.decl().typ.name, value.got); ok {
					items = append(items, item)
				}
			}
			continue
		}
		items = check.arguments(callee, items)
	}
	return items
}

func dartProblem(at protocol.Range, code, message string) protocol.Diagnostic {
	return protocol.Diagnostic{Range: at, Severity: 1, Code: "dart." + code, Source: "one-lsp", Message: message}
}

func (c dartCheck) arguments(callee dartNode, items []protocol.Diagnostic) []protocol.Diagnostic {
	decl := callee.decl()
	// A getter may return a callable object. Do not assume its parameter list.
	if (decl.kind != dartMethod && decl.kind != dartFunction && decl.kind != dartConstructor) || !strings.Contains(decl.label, "(") {
		return items
	}
	named := make(map[string]bool)
	index := 0
	for _, arg := range c.args {
		if len(items) >= 128 {
			return items
		}
		var param dartParam
		if arg.name != "" {
			if named[arg.name] {
				items = append(items, dartProblem(arg.span, "duplicateArgument", "Named argument '"+arg.name+"' was supplied twice."))
				continue
			}
			named[arg.name] = true
			for _, p := range decl.params {
				if p.named && p.name == arg.name {
					param = p
					break
				}
			}
			if param.name == "" {
				items = append(items, dartProblem(arg.span, "unknownArgument", "No named parameter '"+arg.name+"'."))
				continue
			}
		} else {
			if index >= len(decl.params) || decl.params[index].named {
				items = append(items, dartProblem(arg.span, "extraArgument", "Too many positional arguments."))
				continue
			}
			param = decl.params[index]
			index++
		}
		want := param.typ
		if want == "" && arg.got != "" && decl.kind == dartConstructor {
			if r, ok := callee.file.refAt(param.span.Start); ok && r.target.module == "" {
				want = callee.file.dart.decls[r.target.span].typ.name
			}
		}
		if problem, ok := dartMismatch(arg.span, "argument", want, arg.got); ok {
			items = append(items, problem)
		}
	}
	for i, p := range decl.params {
		if len(items) >= 128 {
			break
		}
		if p.required && (p.named && !named[p.name] || !p.named && i >= index) {
			items = append(items, dartProblem(c.target, "missingArgument", "Missing required argument '"+p.name+"'."))
		}
	}
	return items
}

// DartInputs follows just the declaration paths required by this file.
func (idx *Index) DartInputs(path string, load func(string)) {
	f := idx.files[path]
	if f == nil || f.dart == nil {
		return
	}
	imported := cacheDartModules(idx.loadModule(load))
	seen := make(map[binding]bool)
	for _, c := range f.dart.checks {
		if r, ok := f.refAt(c.target.Start); ok && !seen[r.target] {
			seen[r.target] = true
			idx.resolveWith(f, r, imported)
		}
	}
}
