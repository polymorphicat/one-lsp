package lexical

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
)

type nativeFlags struct {
	dirs          []string
	uncertainDirs bool
	macros        map[string]macroSetting
	cacheID       string
}

type macroSetting struct {
	defined, unknown bool
	value, parameter string
}

// SetFallbackFlags is called once, before the session's first scan. Never
// spawn a compiler, expand a response file, run a shell, or read a path
// supplied here. Includes are matched against this workspace's manifest.
func (idx *Index) SetFallbackFlags(flags []string) error {
	profile, err := parseNativeFlags(flags)
	if err == nil && (len(profile.dirs) > 0 || len(profile.macros) > 0) {
		idx.native = profile
	}
	return err
}

func parseNativeFlags(flags []string) (*nativeFlags, error) {
	if len(flags) > 1024 {
		return nil, fmt.Errorf("too many fallbackFlags")
	}
	profile := &nativeFlags{macros: make(map[string]macroSetting)}
	budget := 64 << 10
	for _, arg := range flags {
		budget -= len(arg)
		if len(arg) > 4096 || budget < 0 || strings.ContainsAny(arg, "\x00\r\n") {
			return nil, fmt.Errorf("invalid fallbackFlags")
		}
	}
	var std string
	var opaque bool
	for i := 0; i < len(flags); i++ {
		flag := flags[i]
		switch {
		case strings.HasPrefix(flag, "-std="), strings.HasPrefix(flag, "--std="):
			_, std, _ = strings.Cut(flag, "=")
			continue
		case flag == "-ansi":
			std = ""
			continue
		case strings.HasPrefix(flag, "@"), strings.HasPrefix(flag, "-X"), strings.HasPrefix(flag, "-Wp,"):
			opaque = true
		}
		if len(flag) < 2 || flag[0] != '-' || !strings.ContainsRune("DUI", rune(flag[1])) {
			continue
		}
		value := flag[2:]
		if value == "" && i+1 < len(flags) {
			i++
			value = flags[i]
		}
		if value == "" || strings.HasPrefix(value, "-") {
			return nil, fmt.Errorf("missing value for %s in fallbackFlags", flag[:2])
		}
		if flag[1] == 'I' {
			if len(profile.dirs) >= 128 {
				return nil, fmt.Errorf("too many include paths in fallbackFlags")
			}
			profile.dirs = append(profile.dirs, filepath.Clean(filepath.FromSlash(value)))
			continue
		}
		name, body, hasValue := strings.Cut(value, "=")
		var parameter string
		if flag[1] == 'D' {
			if base, arg, ok := strings.Cut(name, "("); ok {
				parameter, ok = strings.CutSuffix(arg, ")")
				if !ok || !macroIdentifier(parameter) {
					return nil, fmt.Errorf("invalid macro parameter in fallbackFlags")
				}
				name = base
			}
		}
		if !macroIdentifier(name) || flag[1] == 'U' && hasValue {
			return nil, fmt.Errorf("invalid macro in fallbackFlags")
		}
		if !hasValue {
			body = "1"
		}
		profile.macros[name] = macroSetting{defined: flag[1] == 'D', value: body, parameter: parameter}
	}
	if std != "" && !opaque {
		profile.applyStandard(std)
	}
	profile.setCacheID()
	return profile, nil
}

// Key the final definitions. Order matters for repeated -D/-U, but two
// equivalent command lines must not be treated as conflicting build targets.
func (profile *nativeFlags) setCacheID() {
	if len(profile.macros) == 0 {
		return
	}
	digest := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(profile.macros)) {
		setting := profile.macros[name]
		if setting.defined {
			if setting.parameter != "" {
				name += "(" + setting.parameter + ")"
			}
			digest.Write([]byte("-D" + name + "=" + setting.value + "\x00"))
		} else {
			digest.Write([]byte("-U" + name + "\x00"))
		}
	}
	profile.cacheID = string(digest.Sum(nil))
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
	if idx == nil || idx.native == nil && len(idx.compilations) == 0 || Family(path) != "native" {
		return raw
	}
	flags := idx.flagsFor(path)
	if flags == nil || flags.cacheID == "" {
		return raw
	}
	return indexcache.For("native-flags-v2:"+flags.cacheID, raw)
}

func (profile *nativeFlags) configuredInclude(root, name string, known func(string) bool) string {
	if profile.uncertainDirs {
		return ""
	}
	for _, dir := range profile.dirs {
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
