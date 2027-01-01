package lexical

import (
	"context"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Find the class that constrains dispatch. When a subclass inherits a
// method, a call through that subclass cannot dispatch to its siblings.
func (q *pyLookup) dispatchRoot(f *file, r ref) (pyDecl, pyMember) {
	d := q.resolve(f, r.target)
	if d.class() {
		return d, pyMember{}
	}
	if d.file == nil || d.file.py == nil || d.file.partial || q.dynamic {
		return pyDecl{}, pyMember{}
	}
	var owner pyDecl
	var method pyMember
	for span, class := range d.file.py.classes {
		for _, m := range class.members {
			if m.kind == pyMethod && m.span == d.span {
				owner, method = pyDecl{file: d.file, span: span}, m
			}
		}
	}
	if owner.file == nil {
		return pyDecl{}, pyMember{}
	}
	if t := r.target; t.module == pythonMember {
		receiver := q.receiver(f, pyPath{root: binding{span: t.span}})
		if !receiver.class() || receiver.skipOwn || q.dynamic {
			return pyDecl{}, pyMember{}
		}
		receiver.instance = false
		owner = receiver
	}
	return owner, method
}

// Filter by actual nominal base links. Dynamic ABC registration and
// unrelated duck types have no proven edge to this declaration.
func (idx *Index) PythonImplementations(ctx context.Context, uri string, at protocol.Position, load func(string), candidates func(string)) []protocol.Location {
	path := protocol.FilePath(uri)
	f := idx.files[path]
	r, ok := f.refAt(at)
	if !ok || f.py == nil || f.partial {
		return nil
	}
	q := idx.pyNavigator(load)
	owner, method := q.dispatchRoot(f, r)
	if !owner.class() {
		return nil
	}
	if candidates != nil {
		candidates(method.name)
	}
	related := idx.RelatedFiles(path)
	var files []*file
	for name, file := range idx.files {
		if file.py != nil && !file.partial && len(file.py.classes) > 0 && related(name) {
			files = append(files, file)
		}
	}
	var out []protocol.Location
	for _, file := range files {
		for span, class := range file.py.classes {
			if ctx != nil && ctx.Err() != nil {
				return nil
			}
			child := pyDecl{file: file, span: span}
			if child == owner || len(class.bases) == 0 {
				continue
			}
			site, ok := class.implementation(span, method)
			if !ok {
				continue
			}
			q := idx.pyNavigator(load)
			order, valid := q.ancestors(child, make(map[pyDecl]bool))
			if valid && slices.Contains(order, owner) {
				out = append(out, protocol.Location{URI: file.uri, Range: site})
			}
		}
	}
	slices.SortFunc(out, func(a, b protocol.Location) int {
		if n := strings.Compare(a.URI, b.URI); n != 0 {
			return n
		}
		return protocol.Compare(a.Range.Start, b.Range.Start)
	})
	return out
}

func (class pyClass) implementation(span protocol.Range, method pyMember) (protocol.Range, bool) {
	if method.name == "" {
		return span, true
	}
	var match protocol.Range
	for _, m := range class.members {
		if m.name != method.name {
			continue
		}
		if match != (protocol.Range{}) || m.kind != pyMethod || m.receiver != method.receiver {
			return protocol.Range{}, false
		}
		match = m.span
	}
	return match, match != (protocol.Range{})
}
