package lexical

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func (idx *Index) pySignatureAt(loc protocol.Location) pySignature {
	f := idx.files[protocol.FilePath(loc.URI)]
	if f == nil || f.py == nil || f.partial {
		return pySignature{}
	}
	return f.py.signatures[loc.Range]
}

func (idx *Index) pythonReceiver(f *file, variable protocol.Range, imported func(*file, string) *file) (pySignature, protocol.Location, pyLocal) {
	if f == nil || f.py == nil {
		return pySignature{}, protocol.Location{}, pyLocal{}
	}
	local, ok := f.py.locals[variable]
	if !ok {
		return pySignature{}, protocol.Location{}, pyLocal{}
	}
	decl := idx.resolveWith(f, ref{target: local.owner}, imported)
	return idx.pySignatureAt(decl), decl, local
}

func (sig pySignature) find(name string) int {
	return slices.IndexFunc(sig.params, func(p pyParam) bool { return p.name == name })
}

func (p *pyFile) fieldName(span protocol.Range) string {
	for _, class := range p.classes {
		for _, members := range [][]pyMember{class.members, class.setup, class.nested} {
			for _, m := range members {
				if m.span == span {
					return m.name
				}
			}
		}
	}
	for _, sig := range p.signatures {
		if sig.class == "" {
			continue
		}
		for _, field := range sig.params {
			if field.span == span {
				return field.name
			}
		}
	}
	return ""
}

func (idx *Index) PythonHover(uri string, at protocol.Position) *protocol.Hover {
	f := idx.files[protocol.FilePath(uri)]
	r, ok := f.refAt(at)
	if !ok || f.py == nil || (r.target.module != "" && r.target.module != pythonMember) {
		return nil
	}
	sig, _, local := idx.pythonReceiver(f, r.target.span, idx.imported)
	if sig.class == "" {
		return nil
	}
	label := sig.class
	if r.target.module == pythonMember {
		i := sig.find(r.target.name)
		if i < 0 {
			return nil
		}
		label += "." + r.target.name + ": " + sig.params[i].annotation
	} else if local.maybeNone(at) {
		label += " | None"
	}
	return &protocol.Hover{Range: r.span, Contents: label}
}

func (idx *Index) PythonConstructor(loc protocol.Location) *syntax.Signature {
	sig := idx.pyCallable(loc)
	if sig.class == "" {
		return nil
	}
	args := make([]string, 0, len(sig.params))
	result := &syntax.Signature{Parameters: []syntax.Parameter{}}
	for _, arg := range sig.params {
		label := arg.name
		if arg.annotation != "" {
			label += ": " + arg.annotation
		}
		args = append(args, label)
		result.Parameters = append(result.Parameters, syntax.Parameter{Label: label})
	}
	result.Label = "(" + strings.Join(args, ", ") + ") -> " + sig.class
	return result
}

// Intersect call sites with the ordinary lexical references. Avoid following
// all import edges of a module just because a diagnostic was requested.
func (f *file) pythonCallees() map[protocol.Range]binding {
	if len(f.py.literals) == 0 {
		return nil
	}
	callees := make(map[protocol.Range]binding)
	for _, a := range f.py.literals {
		callees[a.callee] = binding{}
	}
	for _, r := range f.refs {
		if _, ok := callees[r.span]; ok {
			callees[r.span] = r.target
		}
	}
	return callees
}

func (idx *Index) PythonInputs(path string, load func(string)) {
	f := idx.files[path]
	if f == nil || f.py == nil || f.partial {
		return
	}
	imported := idx.loadModule(load)
	seen := make(map[binding]bool)
	follow := func(t binding) {
		if t.module != "" && !seen[t] {
			seen[t] = true
			idx.resolveWith(f, ref{target: t}, imported)
		}
	}
	for _, local := range f.py.locals {
		follow(local.owner)
	}
	for _, callee := range f.pythonCallees() {
		follow(callee)
	}
}

func (idx *Index) PythonProblems(ctx context.Context, uri string) []protocol.Diagnostic {
	f := idx.files[protocol.FilePath(uri)]
	if f == nil || f.py == nil || f.partial {
		return nil
	}
	var out []protocol.Diagnostic
	report := func(span protocol.Range, code, message string) {
		out = append(out, protocol.Diagnostic{Range: span, Severity: 1, Source: "one-lsp-python", Code: code, Message: message})
	}
	for _, conflict := range f.py.conflicts {
		code, role := "reportAssignmentType", "variable"
		if conflict.returned {
			code, role = "reportReturnType", "return"
		}
		report(conflict.span, code, fmt.Sprintf("Type %s is not assignable to declared %s type %s", conflict.got, role, conflict.annotation))
	}
	for _, r := range f.refs {
		if r.target.module != pythonMember {
			continue
		}
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		sig, _, local := idx.pythonReceiver(f, r.target.span, idx.imported)
		if sig.class == "" {
			continue
		}
		name := r.target.name
		if local.maybeNone(r.span.Start) {
			report(r.span, "reportOptionalMemberAccess", fmt.Sprintf("%q is not a known attribute of None", name))
		}
		if sig.closed && !strings.HasPrefix(name, "__") && sig.find(name) < 0 {
			report(r.span, "reportAttributeAccessIssue", fmt.Sprintf("Cannot access attribute %q on %s", name, sig.class))
		}
	}
	callees := f.pythonCallees()
	for _, a := range f.py.literals {
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		b := callees[a.callee]
		if b == (binding{}) {
			continue
		}
		q := pyLookup{imported: idx.imported, budget: pyQueryBudget}
		def := q.target(f, b)
		if q.dynamic {
			continue
		}
		sig := idx.pyCallable(def)
		if len(sig.params) == 0 {
			continue
		}
		i := a.index
		if a.keyword != "" {
			i = sig.find(a.keyword)
		} else if idx.pythonBound(f, b, def) {
			i++
		}
		if i < 0 || i >= len(sig.params) {
			continue
		}
		want := sig.params[i]
		if want.kinds.rejects(a.kind) {
			report(a.span, "reportArgumentType", fmt.Sprintf("Argument of type %s cannot be assigned to parameter %q of type %s", a.kind, want.name, want.annotation))
		}
	}
	slices.SortFunc(out, func(a, b protocol.Diagnostic) int { return protocol.Compare(a.Range.Start, b.Range.Start) })
	return out
}
