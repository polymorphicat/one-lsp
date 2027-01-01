package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func (p *pyFile) method(at protocol.Range) pyReceiver {
	for _, class := range p.classes {
		for _, member := range class.members {
			if member.span == at {
				return member.receiver
			}
		}
	}
	return pyStatic
}

func (idx *Index) pythonBound(f *file, target binding, def protocol.Location) bool {
	if target.module != pythonMember {
		return false
	}
	decl := idx.files[protocol.FilePath(def.URI)]
	if decl == nil || decl.py == nil {
		return false
	}
	switch decl.py.method(def.Range) {
	case pyClassBound:
		return true
	case pyInstance:
		q := pyLookup{imported: idx.imported, budget: pyQueryBudget}
		if choices := f.py.choices[target.span]; len(choices) != 0 {
			for _, path := range choices {
				if !q.receiver(f, path).instance {
					return false
				}
			}
			return true
		}
		return q.receiver(f, pyPath{root: binding{span: target.span}}).instance
	}
	return false
}

// BindPythonMethod removes the implicit receiver from both the displayed
// signature and the active argument list. Class.method(obj, arg) is unbound.
func (idx *Index) BindPythonMethod(uri string, at protocol.Position, def protocol.Location, sig *syntax.Signature) {
	f := idx.files[protocol.FilePath(uri)]
	r, ok := f.refAt(at)
	if !ok || len(sig.Parameters) == 0 || !idx.pythonBound(f, r.target, def) {
		return
	}
	label := sig.Parameters[0].Label
	sig.Parameters = sig.Parameters[1:]
	prefix, args, found := strings.Cut(sig.Label, "(")
	if rest, ok := strings.CutPrefix(strings.TrimSpace(args), label); found && ok {
		rest = strings.TrimPrefix(strings.TrimSpace(rest), ",")
		sig.Label = prefix + "(" + strings.TrimSpace(rest)
	}
}

// For an ordinary class with an explicitly typed initializer only the call
// shape is inferred. Its attributes remain open, unlike a plain dataclass.
func (idx *Index) pyCallable(loc protocol.Location) pySignature {
	sig := idx.pySignatureAt(loc)
	f := idx.files[protocol.FilePath(loc.URI)]
	if f == nil || f.py == nil || f.partial || sig.class != "" {
		return sig
	}
	class, ok := f.py.classes[loc.Range]
	if !ok {
		return sig
	}
	for _, m := range class.members {
		if m.name != "__init__" || m.receiver != pyInstance {
			continue
		}
		if init := f.py.signatures[m.span]; len(init.params) > 0 {
			return pySignature{class: class.name, params: init.params[1:]}
		}
	}
	return sig
}

func (f *file) appendPythonMembers(out []protocol.SymbolInfo, query string) []protocol.SymbolInfo {
	for _, class := range f.py.classes {
		for _, member := range class.members {
			if !protocol.ContainsSymbol(member.name, query) {
				continue
			}
			kind := 8 // SymbolKind.Field
			switch member.kind {
			case pyMethod:
				kind = 6
			case pyProperty:
				kind = 7
			}
			out = append(out, protocol.SymbolInfo{Name: member.name, Kind: kind, Container: class.name, Location: protocol.Location{URI: f.uri, Range: member.span}})
		}
	}
	return out
}

// Python uses C3 linearization for multiple inheritance. A depth-first walk
// can select a grandparent before a sibling that overrides the same method.
// Use the linearization only for a branch. Single inheritance stays lazy.
func (q *pyLookup) ancestors(owner pyDecl, visiting map[pyDecl]bool) ([]pyDecl, bool) {
	owner.skipOwn, owner.instance, owner.after = false, false, protocol.Range{}
	if visiting[owner] || q.budget <= 0 {
		return nil, false
	}
	visiting[owner] = true
	defer delete(visiting, owner)
	var sequences [][]pyDecl
	var direct []pyDecl
	for _, b := range owner.file.py.classes[owner.span].bases {
		base := q.resolve(owner.file, b)
		if base.file == nil || base.file.py == nil {
			continue
		}
		base.skipOwn, base.instance = false, false
		direct = append(direct, base)
		parents, valid := q.ancestors(base, visiting)
		if !valid {
			return nil, false
		}
		sequences = append(sequences, append([]pyDecl{base}, parents...))
	}
	sequences = append(sequences, direct)
	var result []pyDecl
	for {
		head, ok := pyNextBase(sequences)
		if !ok {
			for _, remaining := range sequences {
				if len(remaining) != 0 {
					return nil, false
				}
			}
			return result, true
		}
		result = append(result, head)
		for i, s := range sequences {
			if len(s) > 0 && s[0] == head {
				sequences[i] = s[1:]
			}
		}
	}
}

func pyNextBase(sequences [][]pyDecl) (pyDecl, bool) {
next:
	for _, s := range sequences {
		if len(s) == 0 {
			continue
		}
		for _, other := range sequences {
			for i := 1; i < len(other); i++ {
				if s[0] == other[i] {
					continue next
				}
			}
		}
		return s[0], true
	}
	return pyDecl{}, false
}
