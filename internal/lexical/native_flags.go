package lexical

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
)

type nativeFlags struct {
	dirs    []string
	macros  map[string]macroSetting
	cacheID string
}

type macroSetting struct {
	defined, unknown bool
	value            string
}

// SetFallbackFlags is called once, before the session's first scan. Never
// spawn a compiler, expand a response file, run a shell, or read a path
// supplied here. Includes are matched against this workspace's manifest.
func (idx *Index) SetFallbackFlags(flags []string) error {
	if len(flags) == 0 {
		return nil
	}
	if len(flags) > 1024 {
		return fmt.Errorf("too many fallbackFlags")
	}
	profile := &nativeFlags{macros: make(map[string]macroSetting)}
	budget := 64 << 10
	for _, arg := range flags {
		budget -= len(arg)
		if len(arg) > 4096 || budget < 0 || strings.ContainsAny(arg, "\x00\r\n") {
			return fmt.Errorf("invalid fallbackFlags")
		}
	}
	digest := sha256.New()
	for i := 0; i < len(flags); i++ {
		flag := flags[i]
		if len(flag) < 2 || flag[0] != '-' || !strings.ContainsRune("DUI", rune(flag[1])) {
			continue
		}
		value := flag[2:]
		if value == "" && i+1 < len(flags) {
			i++
			value = flags[i]
		}
		if value == "" {
			return fmt.Errorf("missing value for %s in fallbackFlags", flag[:2])
		}
		if flag[1] == 'I' {
			if len(profile.dirs) >= 128 {
				return fmt.Errorf("too many include paths in fallbackFlags")
			}
			profile.dirs = append(profile.dirs, filepath.Clean(filepath.FromSlash(value)))
			continue
		}
		name, body, hasValue := strings.Cut(value, "=")
		if !macroIdentifier(name) || flag[1] == 'U' && hasValue {
			return fmt.Errorf("invalid macro in fallbackFlags")
		}
		if !hasValue {
			body = "1"
		}
		profile.macros[name] = macroSetting{defined: flag[1] == 'D', value: body}
		digest.Write([]byte(flag[:2] + value + "\x00"))
	}
	if len(profile.macros) > 0 {
		profile.cacheID = string(digest.Sum(nil))
	}
	if len(profile.dirs) > 0 || len(profile.macros) > 0 {
		idx.native = profile
	}
	return nil
}

func macroIdentifier(name string) bool {
	if name == "" {
		return false
	}
	for i, c := range name {
		if c != '_' && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// A header selected by -I is a graph edge, never a persisted binding.
// -D and -U do change the immutable syntax facts shared between sessions.
func (idx *Index) NativeCacheKey(path string, raw indexcache.Key) indexcache.Key {
	if idx == nil || idx.native == nil || idx.native.cacheID == "" || Family(path) != "native" {
		return raw
	}
	return indexcache.For("native-flags-v2:"+idx.native.cacheID, raw)
}

func (idx *Index) configuredInclude(root, name string, known func(string) bool) string {
	for _, dir := range idx.native.dirs {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		path := filepath.Join(dir, name)
		if rel, err := filepath.Rel(root, path); err != nil || !filepath.IsLocal(rel) {
			// An unindexed earlier search directory can shadow any later
			// match. Do not silently redirect to an unrelated local file.
			return ""
		}
		if known(path) {
			return path
		}
	}
	return ""
}
