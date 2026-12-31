package rust

import (
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

// Combine additive feature requests without mutating the parsed manifest.
// Cargo permits an ordinary edge and an active platform edge to the same
// dependency. Different providers cannot safely be chosen by map iteration.
func mergeDeps(ordinary, selected map[string]any) (map[string]any, bool) {
	out := make(map[string]any, len(ordinary)+len(selected))
	maps.Copy(out, ordinary)
	complete := true
	for name, value := range selected {
		prev, ok := out[name]
		if !ok {
			out[name] = value
			continue
		}
		a, b := specFor(prev), specFor(value)
		for _, key := range []string{"package", "path", "git", "registry", "version", "workspace"} {
			if !reflect.DeepEqual(a[key], b[key]) {
				complete = false
				delete(out, name)
				break
			}
		}
		if _, ok := out[name]; !ok {
			continue
		}
		first, _ := a["features"].([]any)
		second, _ := b["features"].([]any)
		a["features"] = slices.Concat(first, second)
		a["optional"] = a["optional"] == true && b["optional"] == true
		a["default-features"] = a["default-features"] != false || b["default-features"] != false
		out[name] = a
	}
	return out, complete
}

// Use the same native target in Cargo's platform matcher and the IDE cfg
// graph. Never run a workspace build script to discover additional flags.
func (m *manifest) selectTarget(dev bool) bool {
	complete := true
	for _, selector := range slices.Sorted(maps.Keys(m.Target)) {
		t, ok := m.Target[selector].(map[string]any)
		if !ok || t["dependencies"] == nil && (!dev || t["dev-dependencies"] == nil) {
			continue
		}
		enabled, valid := matchTarget(selector)
		complete = complete && valid
		if !enabled {
			continue
		}
		if deps, ok := t["dependencies"].(map[string]any); ok {
			m.Dependencies, ok = mergeDeps(m.Dependencies, deps)
			complete = complete && ok
		}
		if deps, ok := t["dev-dependencies"].(map[string]any); dev && ok {
			m.DevDependencies, ok = mergeDeps(m.DevDependencies, deps)
			complete = complete && ok
		}
	}
	return complete
}

func dependencySpec(dir, workspace, name string, value any, shared map[string]any, registry bool) (map[string]any, string, []string) {
	spec := specFor(value)
	features := stringsOf(spec["features"])
	if !inherited(value) || registry {
		return spec, dir, features
	}
	if shared[name] == nil {
		return nil, "", nil
	}
	base := specFor(shared[name])
	features = append(features, stringsOf(base["features"])...)
	maps.Copy(base, spec)
	return base, workspace, features
}

func dependencyName(alias string, spec map[string]any) string {
	if name, _ := spec["package"].(string); name != "" {
		return name
	}
	return alias
}

// Both traversals use additive feature sets. Repeated and cyclic requests
// stop once the set for a package no longer changes.
type featureQueue struct {
	requested map[string]map[string]bool
	queued    map[string]bool
	pending   []string
}

func newFeatureQueue() featureQueue {
	return featureQueue{requested: map[string]map[string]bool{}, queued: map[string]bool{}}
}
func (q *featureQueue) add(dir string, features map[string]bool) {
	q.requested[dir] = features
	if !q.queued[dir] {
		q.pending = append(q.pending, dir)
		q.queued[dir] = true
	}
}

func (q *featureQueue) pop() string {
	dir := q.pending[0]
	q.pending = q.pending[1:]
	delete(q.queued, dir)
	return dir
}

func (q *featureQueue) require(dir string, spec map[string]any, explicit, forwarded []string) {
	features, known := q.requested[dir]
	if !known {
		features = map[string]bool{}
	}
	before := len(features)
	if spec["default-features"] != false {
		features["default"] = true
	}
	for _, name := range explicit {
		features[name] = true
	}
	for _, name := range forwarded {
		features[name] = true
	}
	if !known || len(features) > before {
		q.add(dir, features)
	}
}

func matchesMember(rel string, patterns []string) bool {
	// Absolute checkout directories may themselves contain glob characters.
	for _, pattern := range patterns {
		if matched, _ := filepath.Match(filepath.Clean(pattern), rel); matched {
			return true
		}
	}
	return false
}

// An optional dependency normally contributes an implicit feature of the
// same name. An explicit dep: edge suppresses the implicit feature.
func memberFeatures(m manifest, all bool) map[string]bool {
	requested := map[string]bool{"default": true}
	if !all {
		return requested
	}
	m.selectTarget(false)
	for key, value := range m.Dependencies {
		if specFor(value)["optional"] == true {
			requested[key] = true
		}
	}
	for _, values := range m.Features {
		for _, name := range stringsOf(values) {
			if dep, ok := strings.CutPrefix(name, "dep:"); ok {
				delete(requested, dep)
			}
		}
	}
	for key := range m.Features {
		requested[key] = true
	}
	return requested
}

// Project incoming requests onto every selected member without retaining
// unrelated source trees. Explicit all-features mode covers all members.
func workspaceFeatures(manifests map[string]manifest, workspace, base string, all bool) map[string]map[string]bool {
	root := manifests[workspace]
	ws := root.Workspace
	q := newFeatureQueue()
	q.add(base, memberFeatures(manifests[base], all))
	if base == "" || len(ws.Members) == 0 {
		return q.requested
	}
	members := map[string]string{}
	for dir, m := range manifests {
		rel, err := filepath.Rel(workspace, dir)
		if err != nil || !filepath.IsLocal(rel) || m.Package.Name == "" || matchesMember(rel, ws.Exclude) {
			continue
		}
		if dir == workspace || matchesMember(rel, ws.Members) {
			members[dir] = rel
		}
	}
	if members[base] == "" {
		return q.requested
	}
	for dir, rel := range members {
		if dir == base {
			continue
		}
		selected := root.Package.Name == "" || dir == workspace
		if len(ws.DefaultMembers) > 0 {
			selected = matchesMember(rel, ws.DefaultMembers)
		}
		if selected || all {
			q.add(dir, memberFeatures(manifests[dir], all))
		}
	}
	for len(q.pending) > 0 {
		dir := q.pop()
		m := manifests[dir]
		m.selectTarget(false)
		_, enabled, children := activeFeatures(m, q.requested[dir])
		for name, dep := range m.Dependencies {
			spec, from, extra := dependencySpec(dir, workspace, name, dep, ws.Dependencies, false)
			path, _ := spec["path"].(string)
			if path == "" || filepath.IsAbs(path) || spec["optional"] == true && !enabled[name] {
				continue
			}
			dest := filepath.Join(from, path)
			if members[dest] == "" || manifests[dest].Package.Name != dependencyName(name, spec) {
				continue
			}
			q.require(dest, spec, extra, children[name])
		}
	}
	return q.requested
}

// A build output can be shared by multiple targets. Override only the
// selected local crates, without changing dependencies or other clients.
func (in *cargoInputs) applyWorkspaceCfgs(p *project) {
	if !in.options.SetTest && len(in.options.Cfgs) == 0 {
		return
	}
	local := map[string]bool{in.paths[in.target]: true}
	for dir := range in.members {
		if lib := in.library(dir); lib != "" {
			local[lib] = true
		}
		for _, path := range in.selectedTargets(dir) {
			local[in.paths[path]] = true
		}
	}
	for i := range p.Crates {
		k := &p.Crates[i]
		if !local[k.Root] {
			continue
		}
		cfg := &buildOutput{}
		if k.Build != nil {
			*cfg = *k.Build
			cfg.Cfg = slices.Clone(cfg.Cfg)
		}
		for _, item := range in.options.Cfgs {
			if value, remove := strings.CutPrefix(item, "!"); remove {
				cfg.Cfg = slices.DeleteFunc(cfg.Cfg, func(s string) bool { return s == value })
			} else if !slices.Contains(cfg.Cfg, value) {
				cfg.Cfg = append(cfg.Cfg, value)
			}
		}
		if in.options.SetTest && (k.Kind == "" || k.Root == in.paths[in.target]) {
			cfg.Cfg = append(cfg.Cfg, "test")
		}
		k.Build = cfg
	}
}
