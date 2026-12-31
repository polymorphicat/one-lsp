package golang

import (
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/footprint"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// Module configuration changes invalidate this table. Package existence,
// build selection and missing vendor directories are checked on each lookup.
// Never cache a chosen provider across edits to a workspace.
type workspacePlans struct {
	forModule map[string]*workspacePlan
	bytes     uint64
}
type workspacePlan struct {
	dir     string
	file    *modfile.WorkFile
	members []string
	missing bool
	// The version chosen by direct requirements in every member. Each entry
	// borrows its strings from go.mod. A nil map uses the ordinary scan.
	versions map[string]string
}

func (idx *Index) modulePlan(root string) *workspacePlan {
	if len(idx.works) == 0 || idx.options.GoWork == "off" {
		return nil
	}
	if idx.plans.forModule == nil {
		idx.buildPlans()
	}
	return idx.plans.forModule[root]
}

func (idx *Index) buildPlans() {
	plans := workspacePlans{forModule: make(map[string]*workspacePlan)}
	// Repeated overlapping go.work files must not multiply requirement
	// storage without bound. The membership list mirrors the input.
	remaining := 65536
	for dir, w := range idx.works {
		if p := idx.options.GoWork; p != "" && p != "auto" && filepath.Clean(p) != filepath.Join(dir, "go.work") {
			continue
		}
		plan := &workspacePlan{dir: dir, file: w, members: make([]string, 0, len(w.Use))}
		total := 0
		for _, u := range w.Use {
			base := relative(dir, u.Path)
			plan.members = append(plan.members, base)
			if prev := plans.forModule[base]; prev == nil || len(dir) > len(prev.dir) || len(dir) == len(prev.dir) && dir < prev.dir {
				plans.forModule[base] = plan
			}
			if dep := idx.mods[base]; dep != nil {
				total += len(dep.Require)
			} else {
				plan.missing = true
			}
		}
		if !plan.missing && total <= remaining {
			remaining -= total
			plan.versions = make(map[string]string)
			for _, base := range plan.members {
				for _, req := range idx.mods[base].Require {
					m := req.Mod
					if v, ok := plan.versions[m.Path]; !ok || semver.Compare(m.Version, v) > 0 {
						plan.versions[m.Path] = m.Version
					}
				}
			}
		}
		plans.bytes += footprint.Size[workspacePlan]() + footprint.Strings(plan.members) + footprint.Entries(plan.versions)
	}
	plans.bytes += footprint.Entries(plans.forModule)
	idx.plans = plans
}

func (plan *workspacePlan) requirement(path string) module.Version {
	for {
		if version, ok := plan.versions[path]; ok {
			return module.Version{Path: path, Version: version}
		}
		n := strings.LastIndexByte(path, '/')
		if n < 0 {
			return module.Version{}
		}
		path = path[:n]
	}
}

// The reverse import graph is independent of the queried identifier.
// Only store bounded directory edges, never source bytes or go/types objects.
type dependentsGraph struct {
	users map[string][]string
	bytes uint64
}

func (idx *Index) reverseImports() map[string][]string {
	if idx.reverse.users != nil {
		return idx.reverse.users
	}
	rev := make(map[string][]string)
	resolve := idx.queryResolver()
	for dir, files := range idx.dirs {
		seen := map[string]bool{}
		mod := idx.module(dir)
		for _, src := range files {
			for _, imp := range src.imports {
				to := resolve(mod, imp)
				// External directories can never be starting points. A local
				// package may only be reached from another indexed directory.
				if to != "" && !seen[to] && len(idx.dirs[to]) != 0 {
					rev[to] = append(rev[to], dir)
					seen[to] = true
				}
			}
		}
	}
	size := footprint.Entries(rev)
	for key, dirs := range rev {
		size += uint64(len(key)) + footprint.Slice(dirs)
	}
	if size <= 4<<20 {
		idx.reverse = dependentsGraph{rev, size}
	}
	return rev
}
