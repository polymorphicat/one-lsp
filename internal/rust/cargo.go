package rust

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	versions "deps.dev/util/semver"
	"github.com/pelletier/go-toml/v2"
	"golang.org/x/mod/semver"
)

const cratesIO = "registry+https://github.com/rust-lang/crates.io-index"

type manifest struct {
	registry  bool
	Workspace struct {
		Members        []string
		Exclude        []string
		DefaultMembers []string `toml:"default-members"`
		Dependencies   map[string]any
		Package        struct{ Edition, Version string }
	}
	Package struct {
		Name         string
		Version      any
		Edition      any
		Build        any
		AutoBins     *bool
		AutoTests    *bool
		AutoExamples *bool
		AutoBenches  *bool
	}
	Lib struct {
		Name  string
		Path  string
		Macro bool `toml:"proc-macro"`
	}
	Bin, Test, Example, Bench []cargoTarget
	DevDependencies           map[string]any `toml:"dev-dependencies"`
	Dependencies              map[string]any
	Features                  map[string]any
	Target                    map[string]any
}

type cargoTarget struct {
	Name, Path       string
	RequiredFeatures []string `toml:"required-features"`
	kind             string
}

// Cargo discovers both dir/name.rs and dir/name/main.rs. Only a target
// explicitly selected by the editor needs its dev-dependencies and cfg(test).
func (m manifest) targets(dir string, inputs map[string]string) map[string]cargoTarget {
	entries := map[string]cargoTarget{}
	if dir == "" || m.Package.Name == "" {
		return entries
	}
	for _, spec := range []struct {
		kind, folder string
		enabled      *bool
		explicit     []cargoTarget
	}{
		{"bin", "src/bin", m.Package.AutoBins, m.Bin},
		{"test", "tests", m.Package.AutoTests, m.Test},
		{"bench", "benches", m.Package.AutoBenches, m.Bench},
		{"example", "examples", m.Package.AutoExamples, m.Example},
	} {
		byName := map[string]string{}
		if spec.kind == "bin" {
			if path := filepath.Join(dir, "src/main.rs"); inputs[path] != "" {
				byName[m.Package.Name] = path
			}
		}
		prefix := filepath.Join(dir, spec.folder) + string(filepath.Separator)
		for path := range inputs {
			rel, ok := strings.CutPrefix(path, prefix)
			if !ok {
				continue
			}
			name, nested := strings.CutSuffix(rel, string(filepath.Separator)+"main.rs")
			if !nested {
				name = strings.TrimSuffix(rel, ".rs")
			}
			if strings.ContainsRune(name, filepath.Separator) || !packageName.MatchString(name) {
				continue
			}
			if _, conflict := byName[name]; conflict {
				byName[name] = ""
			} else {
				byName[name] = path
			}
		}
		for _, target := range spec.explicit {
			path := byName[target.Name]
			if target.Path != "" {
				if !filepath.IsLocal(target.Path) {
					continue
				}
				path = filepath.Join(dir, target.Path)
			}
			delete(byName, target.Name)
			if inputs[path] != "" && packageName.MatchString(target.Name) {
				target.kind = spec.kind
				entries[path] = target
			}
		}
		if spec.enabled == nil || *spec.enabled {
			for name, path := range byName {
				if path != "" && entries[path].Name == "" {
					entries[path] = cargoTarget{Name: name, kind: spec.kind}
				}
			}
		}
	}
	return entries
}

type lockedPackage struct {
	Name, Version, Checksum, Source string
	Dependencies                    []string
}
type lockfile struct{ Package []lockedPackage }

// A lock edge, not an arbitrary installed version, must select the package.
// Multiple versions require the parent's explicit disambiguation.
func (l lockfile) resolve(parent manifest, name, requirement string) (lockedPackage, bool) {
	var edges []string
	parents := 0
	for _, p := range l.Package {
		if p.Name == parent.Package.Name && p.Version == parent.Package.Version &&
			(p.Source == "" && !parent.registry || p.Source == cratesIO && parent.registry) {
			parents++
			edges = p.Dependencies
		}
	}
	var found lockedPackage
	if parents != 1 {
		return found, false
	}
	for _, edge := range edges {
		fields := strings.Fields(edge)
		if len(fields) == 0 || fields[0] != name {
			continue
		}
		if len(fields) > 2 && fields[2] != "("+cratesIO+")" {
			continue
		}
		for _, p := range l.Package {
			if p.Name != name || p.Source != cratesIO || len(fields) > 1 && fields[1] != p.Version || !matchesCargo(p.Version, requirement) {
				continue
			}
			if found.Name != "" {
				return lockedPackage{}, false
			}
			found = p
		}
	}
	return found, found.Name != ""
}

func matchesCargo(version, requirement string) bool {
	constraint, err := versions.Cargo.ParseConstraint(requirement)
	return err == nil && constraint.Match(version)
}

var packageName = regexp.MustCompile("^[a-zA-Z0-9_-]{1,100}$")

// Use only the standard crates.io cache. Verify both the archive checksum
// and the extracted files used for navigation. Never unpack onto disk.
func readRegistry(pkg lockedPackage, budget int) (dir string, m manifest, files map[string][]byte) {
	if !packageName.MatchString(pkg.Name) || !semver.IsValid("v"+pkg.Version) || len(pkg.Checksum) != 64 || budget <= 0 {
		return
	}
	home := os.Getenv("CARGO_HOME")
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return
		}
		home = filepath.Join(h, ".cargo")
	}
	if !filepath.IsAbs(home) {
		return
	}
	base := pkg.Name + "-" + pkg.Version
	cacheRoot := filepath.Join(home, "registry")
	root, err := os.OpenRoot(cacheRoot)
	if err != nil {
		return
	}
	defer root.Close()
	for _, registry := range []string{"index.crates.io-1949cf8c6b5b557f", "github.com-1ecc6299db9ec823"} {
		cache := filepath.Join("cache", registry, base+".crate")
		st, err := root.Lstat(cache)
		if err != nil || !st.Mode().IsRegular() || st.Size() > 8<<20 {
			continue
		}
		data, err := root.ReadFile(cache)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != pkg.Checksum {
			continue
		}
		z, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			continue
		}
		defer z.Close()
		tr := tar.NewReader(io.LimitReader(z, 64<<20))
		result := map[string][]byte{}
		prefix := filepath.Join("src", registry, base)
		dir = filepath.Join(cacheRoot, prefix)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return "", manifest{}, nil
			}
			rel, ok := strings.CutPrefix(h.Name, base+"/")
			if !ok || h.Typeflag != tar.TypeReg || !filepath.IsLocal(rel) || rel != "Cargo.toml" && !strings.HasSuffix(rel, ".rs") {
				continue
			}
			if h.Size > 8<<20 || h.Size > int64(budget) || len(result) >= 4096 {
				return "", manifest{}, nil
			}
			disk := filepath.Join(prefix, rel)
			st, err := root.Lstat(disk)
			if err != nil || !st.Mode().IsRegular() || st.Size() != h.Size {
				return "", manifest{}, nil
			}
			b, err := io.ReadAll(tr)
			if err != nil || !utf8.Valid(b) {
				return "", manifest{}, nil
			}
			extracted, err := root.ReadFile(disk)
			if err != nil || !bytes.Equal(b, extracted) {
				return "", manifest{}, nil
			}
			if rel == "Cargo.toml" {
				if toml.Unmarshal(b, &m) != nil {
					return "", manifest{}, nil
				}
				continue
			}
			budget -= len(b)
			result[filepath.Join(dir, rel)] = b
		}
		if m.Package.Name == pkg.Name && m.Package.Version == pkg.Version {
			m.registry = true
			return dir, m, result
		}
	}
	return "", manifest{}, nil
}

func inherited(v any) bool {
	spec, _ := v.(map[string]any)
	flag, _ := spec["workspace"].(bool)
	return flag
}
func specFor(value any) map[string]any {
	if spec, ok := value.(map[string]any); ok {
		return maps.Clone(spec)
	}
	return map[string]any{"version": value}
}
func stringsOf(a any) []string {
	var out []string
	if vals, ok := a.([]any); ok {
		for _, v := range vals {
			if name, ok := v.(string); ok {
				out = append(out, name)
			}
		}
	}
	return out
}
func activeFeatures(m manifest, requested map[string]bool) ([]string, map[string]bool, map[string][]string) {
	active := map[string]bool{}
	optional := map[string]bool{}
	children := map[string][]string{}
	names := slices.Sorted(maps.Keys(requested))
	for len(names) > 0 {
		name := names[0]
		names = names[1:]
		if dep, ok := strings.CutPrefix(name, "dep:"); ok {
			optional[dep] = true
			continue
		}
		if dep, feature, ok := strings.Cut(name, "/"); ok {
			if !strings.HasSuffix(dep, "?") {
				optional[dep] = true
			}
			dep = strings.TrimSuffix(dep, "?")
			children[dep] = append(children[dep], feature)
			continue
		}
		if active[name] {
			continue
		}
		vals, exists := m.Features[name]
		if !exists && name == "default" {
			continue
		}
		active[name] = true
		if _, ok := m.Dependencies[name]; ok && !exists {
			optional[name] = true
		}
		names = append(names, stringsOf(vals)...)
	}
	return slices.Sorted(maps.Keys(active)), optional, children
}
