package golang

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// BuildOptions are per connection. Never interpret arbitrary flags, invoke
// the go command, or open a work file outside the session's known roots.
type BuildOptions struct {
	Tags   []string `json:"tags,omitempty"`
	Mod    string   `json:"mod,omitempty"`
	GoWork string   `json:"goWork,omitempty"`
}

func (b BuildOptions) Validate() error {
	switch b.Mod {
	case "", "auto", "vendor", "mod", "readonly":
	default:
		return fmt.Errorf("unsupported goBuild.mod")
	}
	if b.GoWork != "" && b.GoWork != "auto" && b.GoWork != "off" && (!filepath.IsAbs(b.GoWork) || filepath.Base(b.GoWork) != "go.work") {
		return fmt.Errorf("goBuild.goWork must be auto, off, or an absolute go.work path")
	}
	for _, tag := range b.Tags {
		if tag == "" || strings.IndexFunc(tag, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.' }) >= 0 {
			return fmt.Errorf("invalid goBuild.tags")
		}
	}
	return nil
}
func (idx *Index) SetBuild(b BuildOptions) error {
	if err := b.Validate(); err != nil {
		return err
	}
	if idx.isolated || len(idx.files) != 0 {
		return fmt.Errorf("set goBuild before scanning a workspace")
	}
	idx.options = b
	idx.plans = workspacePlans{}
	idx.build.BuildTags = b.Tags
	return nil
}
func (idx *Index) Selected(path string, data []byte) bool { return idx.matches(path, data) }

// go env -w can move the module cache without exporting any environment
// variables. Read only the two path settings, never flags or executable code.
// This function is reachable only from trusted workspace construction.
func configuredCache(goPath string) string {
	if paths := filepath.SplitList(goPath); len(paths) > 0 && filepath.IsAbs(paths[0]) {
		return filepath.Join(paths[0], "pkg", "mod")
	}
	if cache := os.Getenv("GOMODCACHE"); filepath.IsAbs(cache) {
		return cache
	}
	if goPath == "" {
		goPath = os.Getenv("GOPATH")
	}
	file := os.Getenv("GOENV")
	if file == "" {
		if dir, err := os.UserConfigDir(); err == nil {
			file = filepath.Join(dir, "go", "env")
		}
	}
	if filepath.IsAbs(file) {
		for _, line := range strings.Split(string(readFile(file)), "\n") {
			key, value, _ := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
			if key == "GOMODCACHE" && filepath.IsAbs(value) {
				return value
			}
			if key == "GOPATH" && goPath == "" {
				goPath = value
			}
		}
	}
	if paths := filepath.SplitList(goPath); len(paths) > 0 && filepath.IsAbs(paths[0]) {
		return filepath.Join(paths[0], "pkg", "mod")
	}
	return ""
}

// Replace all build-specific state while keeping the index identity held by
// the RPC graph. The session reattaches eligible disk scans and overlays.
func (idx *Index) Reconfigure(b BuildOptions) error {
	if err := b.Validate(); err != nil {
		return err
	}
	if idx.isolated {
		return fmt.Errorf("snapshot build is fixed")
	}
	next := newIndex(idx.build, idx.cache)
	next.mods, next.works, next.invalidConfig = idx.mods, idx.works, idx.invalidConfig
	if err := next.SetBuild(b); err != nil {
		return err
	}
	*idx = *next
	return nil
}
