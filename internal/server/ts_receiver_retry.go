package server

import (
	"cmp"
	"path/filepath"
	"slices"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
)

const (
	tsReceiverRoots = tsFileLimit / 16
	tsReceiverCalls = tsFileLimit
)

type tsReceiverGroup struct {
	name  string
	calls []tsbridge.ReceiverCall
	deps  []string
}

// A receiver without a missing module in the same project cannot
// benefit from another graph. Keep only the most useful roots during
// the scan, breaking ties by path independently of manifest order.
func (v *typeView) tsMissingReceivers(groups []tsReceiverGroup, g *tsInput, missing []tsbridge.MissingReceiver) []tsReceiverGroup {
	for _, m := range missing {
		if g.ctx.Err() != nil {
			return nil
		}
		if _, ok := g.loaded[m.Call.Path]; !ok || !v.sameTSProject(g, m.Call.Path) {
			continue
		}
		absent := false
		var deps []string
		for _, hint := range m.Imports {
			if !g.files.Contains(hint.File) || !v.sameTSProject(g, hint.File) {
				continue
			}
			resolve := v.syntax.ECMAImportResolver(filepath.FromSlash(hint.File))
			dep := filepath.ToSlash(resolve(hint.Spec))
			if dep == "" || !g.files.Contains(dep) || !v.sameTSProject(g, dep) {
				continue
			}
			if _, loaded := g.loaded[dep]; !loaded {
				absent = true
			}
			deps = append(deps, dep)
			if hint.File != m.Call.Path {
				deps = append(deps, hint.File)
			}
		}
		if !absent {
			continue
		}
		if len(groups) == 0 || groups[len(groups)-1].name != m.Call.Path {
			groups = append(groups, tsReceiverGroup{name: m.Call.Path})
		}
		group := &groups[len(groups)-1]
		group.calls = append(group.calls, m.Call)
		for _, dep := range deps {
			if !slices.Contains(group.deps, dep) {
				group.deps = append(group.deps, dep)
			}
		}
	}
	slices.SortFunc(groups, func(a, b tsReceiverGroup) int {
		return cmp.Or(cmp.Compare(len(b.calls), len(a.calls)), cmp.Compare(a.name, b.name))
	})
	if len(groups) > tsReceiverRoots {
		groups = slices.Delete(groups, tsReceiverRoots, len(groups))
	}
	return groups
}

// A single small graph for unresolved calls, separate from the ordinary and
// callback graphs. Only replay recorded offsets, never a new reference search.
func (v *typeView) tsRecheckReceivers(in *tsInput, target tsbridge.Site, text, word string, q tsbridge.MemberQuery, groups []tsReceiverGroup) ([]tsbridge.Site, *tsInput) {
	if v.betweenBatches != nil {
		v.betweenBatches()
	}
	if in.ctx.Err() != nil {
		return nil, nil
	}
	g, _ := v.tsBoundedGraph(in, target.Path, text, tsFileLimit/2, tsInputLimit/2)
	if g == nil {
		return nil, nil
	}
	roots := []string{target.Path}
	var deps []string
	q.CollectReceivers = nil
	for _, group := range groups {
		if len(q.ReceiverCalls) >= tsReceiverCalls || in.ctx.Err() != nil {
			break
		}
		if _, ok := g.read(group.name); !ok {
			continue
		}
		roots = append(roots, group.name)
		q.ReceiverCalls = append(q.ReceiverCalls, group.calls[:min(len(group.calls), tsReceiverCalls-len(q.ReceiverCalls))]...)
		deps = append(deps, group.deps...)
	}
	if len(q.ReceiverCalls) == 0 {
		return nil, nil
	}
	q.ReserveImports = func(inspect tsbridge.ReceiverImports) {
		v.tsBatchImports(g, roots, word, inspect, false, false, deps...)
	}
	part, ok := tsbridge.Members(in.ctx, roots, g.config, g.files, g.read, q)
	if g.unavailable || part.ReferenceTarget != target || in.ctx.Err() != nil {
		return nil, nil
	}
	if !ok {
		return nil, g
	}
	return part.Sites, g
}
