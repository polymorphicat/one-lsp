package lexical

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"gopkg.in/yaml.v3"
)

// DartConfig receives only the bytes supplied by the workspace or snapshot.
// Paths are never opened here. A resolved module still has to pass the same
// manifest and most-specific-root checks as a relative import.
func (idx *Index) DartConfig(path string, src []byte) {
	if src == nil {
		delete(idx.dartPackages, path)
		return
	}
	if idx.dartPackages == nil {
		idx.dartPackages = make(map[string]map[string]string)
	}
	// While a manifest is malformed, do not keep a stale mapping or silently
	// fall back to a parent package.
	idx.dartPackages[path] = nil
	if len(src) > 1<<20 {
		return
	}
	dir := filepath.Dir(path)
	if filepath.Base(path) == "pubspec.yaml" {
		var meta struct{ Name string }
		if yaml.Unmarshal(src, &meta) == nil && dartPackageName(meta.Name) {
			idx.dartPackages[path] = map[string]string{meta.Name: filepath.Join(dir, "lib")}
		}
		return
	}
	var config struct {
		ConfigVersion int
		Packages      []struct{ Name, RootURI, PackageURI string }
	}
	if json.Unmarshal(src, &config) != nil || config.ConfigVersion != 2 {
		return
	}
	roots := make(map[string]string)
	for _, p := range config.Packages {
		if !dartPackageName(p.Name) {
			continue
		}
		if _, exists := roots[p.Name]; exists {
			roots[p.Name] = ""
			continue
		}
		base := dartRootURI(dir, p.RootURI)
		sub, err := url.PathUnescape(p.PackageURI)
		if base == "" || err != nil || !dartPackageSubpath(sub) {
			continue
		}
		roots[p.Name] = filepath.Join(base, filepath.FromSlash(sub))
	}
	idx.dartPackages[path] = roots
}

func dartPackageName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if r != '_' && !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func dartRootURI(dir, value string) string {
	u, err := url.Parse(value)
	if err != nil || u.Path == "" || u.Host != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(u.Path, "\x00\\") {
		return ""
	}
	if u.Scheme == "file" {
		return protocol.FilePath(value)
	}
	if u.Scheme != "" || strings.Contains(u.Path, ":") || strings.HasPrefix(u.Path, "/") {
		return ""
	}
	return filepath.Join(dir, filepath.FromSlash(u.Path))
}

func dartPackageSubpath(s string) bool {
	return !strings.HasPrefix(s, "/") && !strings.ContainsAny(s, "\x00\\:?#") && !strings.Contains("/"+s+"/", "/../")
}

func (idx *Index) dartPath(dir, root, spec string) string {
	raw, err := url.PathUnescape(spec)
	if err != nil || !strings.HasSuffix(raw, ".dart") || strings.ContainsAny(raw, "\x00\\?#") {
		return ""
	}
	pkg, ok := strings.CutPrefix(raw, "package:")
	if !ok {
		if strings.Contains(raw, ":") || strings.HasPrefix(raw, "/") {
			return ""
		}
		return filepath.Join(dir, filepath.FromSlash(raw))
	}
	name, sub, ok := strings.Cut(pkg, "/")
	if !ok || !dartPackageName(name) || !dartPackageSubpath(sub) {
		return ""
	}
	// A workspace config can sit above a member package's own pubspec.
	// Only fall back to the nearest pubspec when there is no resolved config.
	var fallback map[string]string
	var found bool
	for d := dir; ; d = filepath.Dir(d) {
		if table, ok := idx.dartPackages[filepath.Join(d, ".dart_tool", "package_config.json")]; ok {
			fallback = table
			break
		}
		if !found {
			fallback, found = idx.dartPackages[filepath.Join(d, "pubspec.yaml")]
		}
		if d == root || d == filepath.Dir(d) {
			break
		}
	}
	if base := fallback[name]; base != "" {
		return filepath.Join(base, filepath.FromSlash(sub))
	}
	return ""
}
