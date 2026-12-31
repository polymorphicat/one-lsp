package deps

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"deps.dev/util/maven"
)

type Result struct {
	Build   *Build
	Jars    []string
	Missing []string
	Errors  []string
}

func read(path string) []byte {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 4<<20 {
		return nil
	}
	v, _ := os.ReadFile(path)
	return v
}

// Older Central POMs such as Hamcrest 1.3 declare ISO-8859-1.
func readPOM(path string, p *maven.Project) error {
	dec := xml.NewDecoder(bytes.NewReader(read(path)))
	dec.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
		switch strings.ToLower(charset) {
		case "us-ascii", "ascii":
			return input, nil
		case "iso-8859-1", "iso8859-1", "latin1":
			data, err := io.ReadAll(input)
			if err != nil {
				return nil, err
			}
			var utf8 strings.Builder
			utf8.Grow(len(data))
			for _, b := range data {
				utf8.WriteRune(rune(b))
			}
			return strings.NewReader(utf8.String()), nil
		default:
			return nil, fmt.Errorf("unsupported POM encoding %q", charset)
		}
	}
	return dec.Decode(p)
}

type graph struct {
	gradle    bool
	modules   map[key]bool
	variants  map[key]key
	metadata  map[string]bool
	repo      *repository
	workspace map[key]string
	problems  map[string]bool
	boms      map[key]maven.DependencyManagement
}

func (g *graph) pom(k key) (maven.Project, bool) {
	p := g.workspace[k]
	if p == "" {
		p = g.repo.find(artifact{k, "pom"})
	}
	var project maven.Project
	if p == "" {
		g.problems["missing POM "+k.Name()+":"+string(k.Version)] = true
		return project, false
	}
	if err := readPOM(p, &project); err != nil {
		g.problems[fmt.Sprintf("%s: %v", p, err)] = true
		return project, false
	}
	return project, true
}

func (g *graph) inherit(p *maven.Project) {
	seen := map[key]bool{}
	for k := p.Parent.ProjectKey; valid(k) && !seen[k] && len(seen) < 32; {
		seen[k] = true
		parent, ok := g.pom(k)
		if !ok {
			break
		}
		p.MergeParent(parent)
		k = parent.Parent.ProjectKey
	}
	before := len(p.Dependencies)
	if err := p.Interpolate(); err != nil {
		g.problems[err.Error()] = true
	}
	if before > len(p.Dependencies) {
		g.problems[fmt.Sprintf("%s: %d dependencies with unresolved properties", p.ProjectKey.Name(), before-len(p.Dependencies))] = true
	}
}

func (g *graph) effective(p *maven.Project) {
	g.inherit(p)
	p.ProcessDependencies(func(group, id, version maven.String) (maven.DependencyManagement, error) {
		k := key{GroupID: group, ArtifactID: id, Version: version}
		if dm, ok := g.boms[k]; ok {
			return dm, nil
		}
		bom, ok := g.pom(k)
		if !ok {
			return maven.DependencyManagement{}, fs.ErrNotExist
		}
		g.inherit(&bom)
		g.boms[k] = bom.DependencyManagement
		return bom.DependencyManagement, nil
	})
}

type edge struct {
	dep      maven.Dependency
	excludes []maven.Exclusion
	direct   bool
}

// A dependency can arrive through several branches with different exclusions.
// Cache its children once but expand them for each less restrictive path.
type selection struct {
	version  maven.String
	redirect key
	children []maven.Dependency
	paths    [][]maven.Exclusion
}

func (s *selection) covered(exclusions []maven.Exclusion) bool {
	for _, prev := range s.paths {
		if !slices.ContainsFunc(prev, func(x maven.Exclusion) bool {
			return !slices.Contains(exclusions, x)
		}) {
			return true
		}
	}
	return false
}

func (g *graph) selectModule(k key, kind maven.String, result *Result) *selection {
	s := &selection{version: k.Version}
	if v := g.variant(k); v != k {
		s.redirect = v
		return s
	}
	pom, ok := g.pom(k)
	if !ok || pom.Packaging != "pom" {
		ext := "jar"
		if pom.Packaging == "aar" || kind == "aar" {
			ext = "aar"
		}
		path := g.repo.find(artifact{k, ext})
		if path == "" {
			result.Missing = append(result.Missing, k.Name()+":"+string(k.Version))
		} else {
			if g.gradle && ext == "jar" && !strings.HasSuffix(string(k.ArtifactID), "-jvm") {
				if _, checked := g.metadata[path]; !checked {
					g.metadata[path] = hasJVMTarget(path)
				}
				if g.metadata[path] {
					s.redirect = k
					s.redirect.ArtifactID += "-jvm"
					return s
				}
			}
			result.Jars = append(result.Jars, path)
		}
	}
	if ok {
		g.effective(&pom)
		s.children = pom.Dependencies
	}
	return s
}

func (g *graph) classpath(roots []maven.Project) Result {
	var result Result
	var queue []edge
	managed := map[maven.DependencyKey]maven.Dependency{}
	g.problems = make(map[string]bool)
	g.boms = make(map[key]maven.DependencyManagement)
	for _, p := range roots {
		// Interpolation mutates the model. Read a fresh copy for every round.
		if path := g.workspace[p.ProjectKey]; path != "" {
			var model maven.Project
			if err := readPOM(path, &model); err != nil {
				g.problems[path+": "+err.Error()] = true
				continue
			}
			p = model
		}
		g.effective(&p)
		for _, d := range p.DependencyManagement.Dependencies {
			managed[d.Key()] = d
		}
		for _, d := range p.Dependencies {
			queue = append(queue, edge{dep: d, direct: true})
		}
	}
	seen := map[maven.DependencyKey]*selection{}
	for len(queue) > 0 && len(seen) < 2048 {
		e := queue[0]
		queue = queue[1:]
		d := e.dep
		dk := d.Key()
		if d.Classifier != "" || (dk.Type != "jar" && dk.Type != "aar" && dk.Type != "bundle") || d.Scope == "system" {
			continue
		}
		if !e.direct {
			if d.Optional.Boolean() || d.Scope == "test" || d.Scope == "provided" {
				continue
			}
			if m, ok := managed[dk]; ok {
				if m.Version != "" {
					d.Version = m.Version
				}
				d.Exclusions = slices.Concat(d.Exclusions, m.Exclusions)
			}
		}
		if slices.ContainsFunc(e.excludes, func(x maven.Exclusion) bool {
			return (x.GroupID == "*" || x.GroupID == d.GroupID) && (x.ArtifactID == "*" || x.ArtifactID == d.ArtifactID)
		}) {
			continue
		}
		// Maven singleton constraints such as [1.2.0] name exactly one version.
		if v := string(d.Version); strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") && !strings.Contains(v, ",") {
			d.Version = maven.String(v[1 : len(v)-1])
		}
		k := key{GroupID: d.GroupID, ArtifactID: d.ArtifactID, Version: d.Version}
		if g.workspace[k] != "" || g.modules[k] {
			continue
		}
		if !valid(k) {
			g.problems["unresolved "+k.Name()+":"+string(k.Version)] = true
			continue
		}
		selected := seen[dk]
		if selected == nil {
			selected = g.selectModule(k, dk.Type, &result)
			seen[dk] = selected
		}
		if selected.version != d.Version {
			continue
		}
		exclusions := slices.Concat(e.excludes, d.Exclusions)
		if selected.covered(exclusions) {
			continue
		}
		if len(selected.paths) >= 64 {
			g.problems["too many exclusion paths for "+k.Name()] = true
			continue
		}
		selected.paths = append(selected.paths, exclusions)
		if v := selected.redirect; v.ArtifactID != "" {
			// JVM redirects keep their original depth and precedence.
			e.dep.GroupID, e.dep.ArtifactID, e.dep.Version = v.GroupID, v.ArtifactID, v.Version
			queue = slices.Insert(queue, 0, e)
			continue
		}
		for _, dep := range selected.children {
			queue = append(queue, edge{dep: dep, excludes: exclusions})
		}
	}
	if len(queue) > 0 {
		g.problems["classpath exceeds 2048 dependencies"] = true
	}
	for err := range g.problems {
		result.Errors = append(result.Errors, err)
	}
	return result
}

// Resolve is the offline path used for all LSP requests.
func Resolve(root string) Result {
	b, err := imported(root)
	if b != nil {
		return b.result()
	}
	r := resolve(root, localRepository(), nil)
	if err != nil {
		r.Errors = append(r.Errors, "Using offline resolver, re-import build: "+err.Error())
	}
	return r
}

// Sync is available only through the explicit CLI command.
func Sync(root string, progress io.Writer) Result {
	if progress == nil {
		progress = io.Discard
	}
	return resolve(root, localRepository(), progress)
}

func resolve(root string, repo *repository, progress io.Writer) Result {
	g := graph{repo: repo, workspace: map[key]string{}}
	var roots []maven.Project
	var local, issues []string
	catalogPath := filepath.Join(root, "gradle", "libs.versions.toml")
	cat, err := readCatalog(read(catalogPath))
	if err != nil {
		issues = append(issues, catalogPath+": "+err.Error())
		cat = catalog{}
	}
	props := read(filepath.Join(root, "gradle.properties"))
	g.modules = gradleSources(root, props)
	g.variants = make(map[key]key)
	g.metadata = make(map[string]bool)
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			issues = append(issues, err.Error())
			return nil
		}
		if d.IsDir() {
			if path != root {
				switch d.Name() {
				case "build", "out", "target", "node_modules", "buildSrc", "build-support":
					return filepath.SkipDir
				}
				if strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		switch d.Name() {
		case "pom.xml":
			var p maven.Project
			if err := readPOM(path, &p); err != nil {
				issues = append(issues, path+": "+err.Error())
				return nil
			}
			if p.GroupID == "" {
				p.GroupID = p.Parent.GroupID
			}
			if p.Version == "" {
				p.Version = p.Parent.Version
			}
			g.workspace[p.ProjectKey] = path
			roots = append(roots, maven.Project{ProjectKey: p.ProjectKey})
		case "build.gradle.kts", "build.gradle":
			if regular(filepath.Join(filepath.Dir(path), "pom.xml")) {
				return nil
			}
			g.gradle = true
			properties := props
			projectCatalog := cat
			if dir := filepath.Dir(path); dir != root {
				if sub := read(filepath.Join(dir, "gradle.properties")); len(sub) > 0 {
					properties = slices.Concat(props, []byte("\n"), sub)
				}
				// A workspace may contain several standalone Gradle builds.
				if file := filepath.Join(dir, "gradle", "libs.versions.toml"); regular(file) {
					var err error
					if projectCatalog, err = readCatalog(read(file)); err != nil {
						issues = append(issues, file+": "+err.Error())
						projectCatalog = catalog{}
					}
				}
			}
			p, problems := gradleProject(path, read(path), projectCatalog, properties)
			issues = append(issues, problems...)
			roots = append(roots, p)
		default:
			dir := filepath.Base(filepath.Dir(path))
			if (dir == "libs" || dir == "lib") && (strings.HasSuffix(path, ".jar") || strings.HasSuffix(path, ".aar")) && !strings.HasSuffix(path, "-sources.jar") && !strings.HasSuffix(path, "-javadoc.jar") {
				local = append(local, path)
			}
		}
		return nil
	})
	var result Result
	for round := 0; ; round++ {
		result = g.classpath(roots)
		if progress == nil || g.repo.stopped || len(g.repo.pending) == 0 {
			break
		}
		if round >= 32 || len(g.repo.paths) > 5000 {
			issues = append(issues, "dependency sync limit reached")
			break
		}
		fmt.Fprintf(progress, "Resolving dependencies (round %d): %d files to fetch, %d JARs available.\n", round+1, len(g.repo.pending), len(result.Jars))
		g.repo.fetchPending()
	}
	result.Jars = append(local, result.Jars...)
	for _, err := range g.repo.failed {
		issues = append(issues, err.Error())
	}
	result.Errors = append(result.Errors, issues...)
	slices.Sort(result.Errors)
	return result
}
