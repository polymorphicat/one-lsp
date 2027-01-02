package lexical

import (
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Unknown source() calls can replace names, but never create module paths.
const rUnknownSource = "\x00r:unknown-source"

func (r *rScan) call(n *ts.Node, s *scope) {
	fn, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
	if fn == nil {
		return
	}
	name := r.identifier(fn)
	_, shadowed := s.lookup(name)
	if fn.Kind() == "namespace_operator" && r.identifier(fn.ChildByFieldName("lhs")) == "base" &&
		r.text(fn.ChildByFieldName("operator")) == "::" {
		name = r.identifier(fn.ChildByFieldName("rhs"))
		shadowed = false
	}
	if !shadowed {
		switch name {
		case "source":
			// A conditional or delayed call is not an unconditional import.
			if r.outer == nil {
				if path, spec := r.literalSource(args); spec != "" && !r.changedDir &&
					s == r.top && n.Parent().Kind() == "program" && !n.HasError() {
					r.module(path, spec)
					r.source = r.span(path)
				} else {
					r.reference(fn, binding{module: rUnknownSource})
					r.source = r.span(fn)
				}
			}
			r.walk(args, s)
			return
		case "setwd":
			if r.outer == nil {
				r.changedDir = true
			}
		case "quote", "expression", "substitute", "bquote", "alist", "library", "require":
			return
		case "with", "within", "subset", "transform":
			// Expressions beyond the data argument can resolve to columns.
			if args != nil {
				r.walk(args.ChildByFieldName("argument"), s)
			}
			return
		}
	}
	if fn.Kind() == "identifier" {
		r.read(fn, s, true)
	} else {
		r.walk(fn, s)
	}
	r.walk(args, s)
}

// Only a plain string in the file slot is a path. A named local environment,
// a changed working directory or computed arguments require evaluation.
func (r *rScan) literalSource(args *ts.Node) (*ts.Node, string) {
	if args == nil {
		return nil, ""
	}
	var path *ts.Node
	for i, count := uint(0), args.NamedChildCount(); i < count; i++ {
		arg := args.NamedChild(i)
		if arg.Kind() == "comment" {
			continue
		}
		if arg.Kind() != "argument" || path != nil {
			return nil, ""
		}
		if name := arg.ChildByFieldName("name"); name != nil && r.identifier(name) != "file" {
			return nil, ""
		}
		path = arg.ChildByFieldName("value")
	}
	if path == nil || path.Kind() != "string" {
		return nil, ""
	}
	raw := r.text(path)
	if len(raw) < 3 || raw[0] != '"' && raw[0] != '\'' || raw[len(raw)-1] != raw[0] {
		return nil, ""
	}
	spec := raw[1 : len(raw)-1]
	if strings.ContainsAny(spec, "\\:\x00\r\n") || strings.HasPrefix(spec, "~") ||
		filepath.IsAbs(spec) || Language(spec) != "r" {
		return nil, ""
	}
	return path, spec
}

// R interprets relative paths against the process working directory. Consider
// the project root and the script directory. A collision has no safe winner.
func rSourcePath(root, local, spec string, check func(string) bool) string {
	project := filepath.Join(root, filepath.FromSlash(spec))
	if check(local) {
		if project != local && check(project) {
			return ""
		}
		return local
	}
	if project != local && check(project) {
		return project
	}
	return ""
}

// Resolve against the current revision. A source may be repeated or replace
// an earlier definition. Missing files, computed edges and cycles prevent a
// fallback to stale exports. Only unconditional sources are recorded.
func rIncluded(start *file, t binding, imported func(*file, string) *file) protocol.Location {
	name, call := strings.CutPrefix(t.name, rCallPrefix)
	active := make(map[*file]bool)
	budget := 256
	var visit func(f *file) (protocol.Location, bool)
	visit = func(f *file) (protocol.Location, bool) {
		if f == nil || f.partial || active[f] || budget == 0 {
			return protocol.Location{}, true
		}
		budget--
		active[f] = true
		defer delete(active, f)

		local, defined := f.exports[name]
		if f == start && defined && protocol.Compare(local.span.Start, t.span.Start) > 0 {
			defined = false
		}
		if defined && local.module != "" {
			return protocol.Location{}, true
		}
		for i := len(f.refs) - 1; i >= 0; i-- {
			edge := f.refs[i]
			if edge.target.module == "" || edge.target.name != "" {
				continue
			}
			if f == start && protocol.Compare(edge.span.Start, t.span.Start) > 0 {
				continue
			}
			if defined && protocol.Compare(local.span.Start, edge.span.Start) > 0 {
				break
			}
			if edge.target.module == rUnknownSource {
				return protocol.Location{}, true
			}
			if loc, stop := visit(imported(f, edge.target.module)); stop {
				return loc, true
			}
		}
		if defined && (!call || f.exports[t.name] == local) {
			return protocol.Location{URI: f.uri, Range: local.span}, true
		}
		return protocol.Location{}, defined
	}
	loc, _ := visit(start)
	return loc
}

// Only an explicit function body can serve as an implementation. A callback
// parameter, local value or package member has no verified body here.
func (idx *Index) RImplementation(uri string, at protocol.Position) []protocol.Location {
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return nil
	}
	f := idx.files[protocol.FilePath(defs[0].URI)]
	if f == nil || f.lang != "r" {
		return nil
	}
	for _, sym := range f.outline {
		if sym.kind == 12 && sym.span == defs[0].Range {
			return defs
		}
	}
	return nil
}
