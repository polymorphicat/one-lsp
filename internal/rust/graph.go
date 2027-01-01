package rust

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"

	"github.com/pelletier/go-toml/v2"
)

const (
	maxSourceFiles = 4096
	maxSourceBytes = 32 << 20
)

// cargoInputs lives for one load. Workspace paths are supplied by the session.
// Only a verified registry package may contribute additional source bytes.
type cargoInputs struct {
	options                       Options
	members                       map[string]map[string]bool
	root, target, base, workspace string
	standalone                    string
	paths                         map[string]string // local path -> analysis path
	manifests                     map[string]manifest
	lock                          lockfile
	entries                       map[string]map[string]cargoTarget
	selectedDirs                  map[string]bool
	registry                      []registrySources
	registryFiles                 int
	cached                        map[string]string
	budget                        int
}

func collectInputs(root, target string, paths []string, read func(string) ([]byte, error)) (*cargoInputs, error) {
	in := &cargoInputs{
		root: root, target: target, paths: map[string]string{}, manifests: map[string]manifest{},
		cached: map[string]string{}, budget: maxSourceBytes,
	}
	locks := map[string]lockfile{}
	for _, path := range paths {
		rel, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		dir := filepath.Dir(path)
		switch {
		case filepath.Ext(path) == ".rs":
			in.paths[path] = "/src/" + filepath.ToSlash(rel)
		case filepath.Base(path) == "Cargo.lock":
			data, err := read(path)
			var lock lockfile
			if err == nil && len(data) <= 4<<20 && toml.Unmarshal(data, &lock) == nil {
				locks[dir] = lock
			}
		case filepath.Base(path) == "Cargo.toml":
			data, err := read(path)
			var m manifest
			if err == nil && toml.Unmarshal(data, &m) == nil {
				in.manifests[dir] = m
			}
		}
	}
	if in.paths[target] == "" {
		return nil, errors.New("Rust file not supplied")
	}
	in.base = in.owner(target)
	in.workspace = in.workspaceRoot(locks)
	in.lock = locks[in.workspace]
	// A dependency may contribute its library without contributing any of
	// its binaries or tests. Track those roots too, so a later query in a
	// different target loads its own Cargo graph instead of a detached file.
	packages := map[string]map[string]string{}
	for path, virtual := range in.paths {
		dir := in.owner(path)
		if packages[dir] == nil {
			packages[dir] = map[string]string{}
		}
		packages[dir][path] = virtual
	}
	in.entries = make(map[string]map[string]cargoTarget, len(packages))
	for dir, sources := range packages {
		in.entries[dir] = in.manifests[dir].targets(dir, sources)
	}
	return in, nil
}

func (in *cargoInputs) owner(path string) string {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if _, ok := in.manifests[dir]; ok {
			return dir
		}
		if dir == in.root || filepath.Dir(dir) == dir {
			return ""
		}
	}
}

func (in *cargoInputs) workspaceRoot(locks map[string]lockfile) string {
	for dir := in.base; dir != ""; dir = filepath.Dir(dir) {
		w := in.manifests[dir].Workspace
		if w.Members != nil || w.Package.Edition != "" || w.Package.Version != "" || w.Dependencies != nil || locks[dir].Package != nil {
			return dir
		}
		if dir == in.root || filepath.Dir(dir) == dir {
			break
		}
	}
	return in.base
}

func (in *cargoInputs) selectedEntry(dir, path string) bool {
	if in.options.AllTargets && in.members[dir] != nil {
		return true
	}
	return dir == in.base && (path == in.target || path == filepath.Join(dir, "src/main.rs"))
}

func (in *cargoInputs) selected(path string) bool {
	dir := in.owner(path)
	if !in.selectedDirs[dir] {
		return false
	}
	if _, isEntry := in.entries[dir][path]; isEntry && !in.selectedEntry(dir, path) && in.paths[path] != in.library(dir) {
		return false
	}
	if in.standalone == "" || in.base != "" {
		return true
	}
	// Only a conventional crate root gives us evidence for nested modules.
	entryDir := filepath.Dir(in.standalone)
	if filepath.Dir(path) == entryDir {
		return true
	}
	switch filepath.Base(in.standalone) {
	case "lib.rs", "main.rs":
		rel, err := filepath.Rel(entryDir, path)
		return err == nil && filepath.IsLocal(rel)
	}
	return false
}

// Without a Cargo manifest, main.rs and lib.rs are independent crate
// roots. Supply both when present. A file being in the virtual file set
// alone does not make its modules reachable from the active crate.
func (in *cargoInputs) standaloneRoots() []string {
	if in.base == "" {
		for dir := filepath.Dir(in.target); ; dir = filepath.Dir(dir) {
			var entries []string
			for _, name := range []string{"lib.rs", "main.rs"} {
				if path := filepath.Join(dir, name); in.paths[path] != "" {
					entries = append(entries, path)
				}
			}
			if len(entries) > 0 {
				return entries
			}
			if dir == in.root || filepath.Dir(dir) == dir {
				break
			}
		}
	}
	return []string{in.target}
}

func (in *cargoInputs) library(dir string) string {
	path := in.manifests[dir].Lib.Path
	if path == "" {
		path = "src/lib.rs"
	}
	return in.paths[filepath.Join(dir, path)]
}

type registrySources struct {
	dir   string
	files map[string][]byte
	size  int
}

func (in *cargoInputs) registryDir(pin lockedPackage) string {
	if in.options.sourceOnly {
		return ""
	}
	key := pin.Name + "@" + pin.Version
	if dir, ok := in.cached[key]; ok {
		return dir
	}
	if len(in.cached) >= 128 {
		return ""
	}
	dir, m, src := readRegistry(pin, in.budget)
	if dir == "" || len(src)+in.registryFiles > maxSourceFiles {
		in.cached[key] = ""
		return ""
	}
	in.cached[key] = dir
	in.manifests[dir] = m
	before := in.budget
	for file, data := range src {
		in.budget -= len(data)
		rel, _ := filepath.Rel(dir, file)
		in.paths[file] = "/registry/" + key + "/" + filepath.ToSlash(rel)
	}
	in.registryFiles += len(src)
	in.registry = append(in.registry, registrySources{dir: dir, files: src, size: before - in.budget})
	return dir
}

// Resolution has no access to the editor or the native analysis database.
// A dependency can add features to an already processed crate, so process it
// again only when its requested feature set grows.
type cargoResolver struct {
	*cargoInputs
	queue      featureQueue
	limitation string
	includeDev bool
}

func (r *cargoResolver) incomplete(reason string) {
	if r.limitation == "" {
		r.limitation = reason
	}
}

func (in *cargoInputs) resolve() (project, string) {
	r := cargoResolver{cargoInputs: in, queue: newFeatureQueue()}
	in.members = workspaceFeatures(in.manifests, in.workspace, in.base, in.options.AllFeatures)
	r.selectMembers()
	// Give normal dependencies first access to the bounded registry cache.
	// Development-only crates must not evict the libraries used in production.
	crates := map[string][]crate{}
	r.includeDev = !in.options.AllTargets
	r.drain(crates)
	if !r.includeDev {
		r.includeDev = true
		for _, dir := range slices.Sorted(maps.Keys(in.members)) {
			if len(in.selectedTargets(dir)) != 0 {
				r.queue.add(dir, r.queue.requested[dir])
			}
		}
		r.drain(crates)
	}
	in.selectedDirs = make(map[string]bool, len(crates))
	var p project
	for _, dir := range slices.Sorted(maps.Keys(crates)) {
		in.selectedDirs[dir] = true
		p.Crates = append(p.Crates, crates[dir]...)
	}
	if len(p.Crates) == 0 {
		r.incomplete("standaloneRustFile")
		roots := in.standaloneRoots()
		in.standalone = roots[0]
		for _, path := range roots {
			entry := crate{Name: "one_lsp", Root: in.paths[path], Edition: "2021", Deps: map[string]string{}}
			if filepath.Base(path) == "main.rs" {
				entry.Name, entry.Kind = "one_lsp_bin", "bin"
			}
			p.Crates = append(p.Crates, entry)
		}
	}
	return p, r.limitation
}

func (r *cargoResolver) selectMembers() {
	r.queue.add(r.base, maps.Clone(r.members[r.base]))
	if !r.options.AllFeatures && !r.options.AllTargets {
		return
	}
	for _, dir := range slices.Sorted(maps.Keys(r.members)) {
		if dir == r.base {
			continue
		}
		if r.library(dir) != "" || len(r.selectedTargets(dir)) > 0 {
			r.queue.add(dir, maps.Clone(r.members[dir]))
		}
	}
}

func (r *cargoResolver) drain(crates map[string][]crate) {
	for len(r.queue.pending) > 0 {
		dir := r.queue.pop()
		crates[dir] = r.packageCrates(dir)
	}
}

func (in *cargoInputs) selectedTargets(dir string) []string {
	var entries []string
	for path := range in.entries[dir] {
		if in.selectedEntry(dir, path) {
			entries = append(entries, path)
		}
	}
	slices.Sort(entries)
	return entries
}

func (r *cargoResolver) packageCrates(dir string) []crate {
	m := r.manifests[dir]
	if m.Package.Name == "" {
		return nil
	}
	edition := r.inheritPackage(&m)
	build := r.buildScript(dir, m.Package.Build)
	if m.Lib.Macro {
		r.incomplete("rustProcMacroPartial")
	}
	entries := r.selectedTargets(dir)
	dev := r.includeDev && slices.ContainsFunc(entries, func(path string) bool { return r.entries[dir][path].kind != "bin" })
	if !m.selectTarget(dev) {
		r.incomplete("cargoTargetDependencies")
	}
	// A dependency can also be an edited workspace member. Give it the
	// same unified feature set regardless of which document opened first.
	// "default" is a synthetic seed of workspace selection. Only an
	// actual dependency edge may opt a dependency into default features.
	for feature := range r.members[dir] {
		if feature != "default" {
			r.queue.requested[dir][feature] = true
		}
	}
	features, optional, children := activeFeatures(m, r.queue.requested[dir])
	deps := r.links(dir, m, m.Dependencies, optional, children)
	var devLinks map[string]string
	if dev {
		// A dependency may be both normal and dev-only with additional
		// features. Process both edges; only test-like targets get dev links.
		devLinks = r.links(dir, m, m.DevDependencies, optional, children)
	}
	template := crate{buildPath: build, Features: features, Edition: edition, Dir: virtualDir(r.root, dir)}
	var result []crate
	lib := r.library(dir)
	if lib != "" {
		k := template
		k.Name = m.Lib.Name
		if k.Name == "" {
			k.Name = m.Package.Name
		}
		k.Root, k.Deps, k.ProcMacro = lib, maps.Clone(deps), m.Lib.Macro
		result = append(result, k)
		deps[k.Name] = lib
	}
	for _, path := range entries {
		t := r.entries[dir][path]
		if r.paths[path] == lib || slices.ContainsFunc(t.RequiredFeatures, func(feature string) bool { return !slices.Contains(features, feature) }) {
			continue
		}
		k := template
		k.Name, k.Kind, k.Root, k.Deps = t.Name, t.kind, r.paths[path], maps.Clone(deps)
		if t.kind != "bin" {
			maps.Copy(k.Deps, devLinks)
		}
		result = append(result, k)
	}
	return result
}

func (r *cargoResolver) inheritPackage(m *manifest) string {
	pkg := r.manifests[r.workspace].Workspace.Package
	if inherited(m.Package.Version) {
		m.Package.Version = pkg.Version
		if pkg.Version == "" {
			r.incomplete("cargoWorkspaceInheritance")
		}
	} else if m.Package.Version == nil {
		m.Package.Version = "0.0.0"
	}
	edition, _ := m.Package.Edition.(string)
	if inherited(m.Package.Edition) {
		edition = pkg.Edition
	}
	if edition != "" {
		return edition
	}
	if m.Package.Edition != nil {
		r.incomplete("cargoWorkspaceInheritance")
	}
	return "2015"
}

func (r *cargoResolver) buildScript(dir string, value any) string {
	if value == false {
		return ""
	}
	name, explicit := value.(string)
	if !explicit {
		name = "build.rs"
	}
	path := filepath.Join(dir, name)
	if filepath.IsLocal(name) && r.owner(path) == dir && r.paths[path] != "" {
		return r.paths[path]
	}
	if value != nil {
		r.incomplete("rustGeneratedCode")
	}
	return ""
}

func (r *cargoResolver) links(dir string, m manifest, specs map[string]any, optional map[string]bool, children map[string][]string) map[string]string {
	deps := map[string]string{}
	shared := r.manifests[r.workspace].Workspace.Dependencies
	for _, name := range slices.Sorted(maps.Keys(specs)) {
		spec, from, extra := dependencySpec(dir, r.workspace, name, specs[name], shared, m.registry)
		if spec == nil {
			r.incomplete("cargoWorkspaceInheritance")
			continue
		}
		if spec["optional"] == true && !optional[name] {
			continue
		}
		pkg := dependencyName(name, spec)
		to := r.destination(m, from, pkg, spec)
		if to == "" || r.manifests[to].Package.Name != pkg || r.library(to) == "" {
			r.incomplete("rustDependenciesUnavailable")
			continue
		}
		alias := name
		if lib := r.manifests[to].Lib.Name; spec["package"] == nil && lib != "" {
			alias = lib
		}
		deps[alias] = r.library(to)
		r.queue.require(to, spec, extra, children[name])
	}
	return deps
}

func (r *cargoResolver) destination(m manifest, from, pkg string, spec map[string]any) string {
	if path, _ := spec["path"].(string); path != "" {
		if filepath.IsAbs(path) || m.registry {
			return ""
		}
		dir := filepath.Join(from, path)
		if r.manifests[dir].registry {
			return ""
		}
		return dir
	}
	version, ok := spec["version"].(string)
	if !ok || spec["git"] != nil || spec["registry"] != nil {
		return ""
	}
	pin, ok := r.lock.resolve(m, pkg, version)
	if !ok {
		return ""
	}
	return r.registryDir(pin)
}
