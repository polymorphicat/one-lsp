package deps

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

//go:embed one-lsp.gradle
var gradleScript []byte

type SourceSet struct {
	Dirs []string `json:"dirs"`
	Jars []string `json:"jars"`
}

// Each module retains its own artifact order, including version conflicts.
type Module struct {
	Sets []SourceSet `json:"sets,omitempty"`
	Dir  string      `json:"dir"`
	Main []string    `json:"main"`
	Test []string    `json:"test"`
}
type Build struct {
	Tool        string
	Root        string
	Fingerprint string
	Modules     []Module
}

func buildFile(root string) string {
	return filepath.Join(localRepository().cache, ".builds", fmt.Sprintf("%x.json", sha256.Sum256([]byte(root))))
}

// IsBuildInput is shared by the snapshot fingerprint and the file watcher.
func IsBuildInput(path string) bool {
	n := filepath.Base(path)
	switch n {
	case "pom.xml", "maven.config", "extensions.xml", "gradle.properties", "gradle.lockfile", "gradle-wrapper.properties", "maven-wrapper.properties":
		return true
	}
	if strings.Contains(filepath.ToSlash(path), "/buildSrc/") {
		switch filepath.Ext(n) {
		case ".kt", ".groovy", ".java":
			return true
		}
	}
	return strings.HasSuffix(n, ".gradle") || strings.HasSuffix(n, ".gradle.kts") || strings.HasSuffix(n, ".versions.toml")
}

func buildInputs(root string) string {
	h := sha256.New()
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		n := d.Name()
		if d.IsDir() {
			if path != root && (n == "target" || n == "build" || n == "node_modules" || strings.HasPrefix(n, ".") && n != ".mvn") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && IsBuildInput(path) {
			fmt.Fprintf(h, "%s\x00%x\n", path, sha256.Sum256(read(path)))
		}
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil))
}

// Loading a snapshot must never start a build, even for a modified project.
func imported(root string) (*Build, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	file := buildFile(root)
	if !regular(file) {
		return nil, nil
	}
	var b Build
	if err = json.Unmarshal(read(file), &b); err != nil {
		return nil, err
	}
	if b.Root != root || b.Fingerprint != buildInputs(root) {
		return nil, errors.New("build inputs changed")
	}
	return &b, nil
}

func (b *Build) result() Result {
	r := Result{Build: b}
	seen := map[string]bool{}
	for _, m := range b.Modules {
		lists := [][]string{m.Main, m.Test}
		for _, set := range m.Sets {
			lists = append(lists, set.Jars)
		}
		for _, list := range lists {
			for _, p := range list {
				if seen[p] {
					continue
				}
				seen[p] = true
				if !filepath.IsAbs(p) || !regular(p) {
					r.Missing = append(r.Missing, p)
				} else {
					r.Jars = append(r.Jars, p)
				}
			}
		}
	}
	return r
}

func Forget(root string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	err = os.Remove(buildFile(abs))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Import executes trusted project code. Only the explicit CLI command calls
// this function. A failed or cancelled build never replaces a good snapshot.
func Import(ctx context.Context, root, tool string, wrapper bool, extra []string, out io.Writer) (*Build, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if tool == "" {
		if regular(filepath.Join(root, "pom.xml")) {
			tool = "maven"
		} else {
			tool = "gradle"
		}
	}
	var program string
	switch tool {
	case "maven":
		program = "mvn"
	case "gradle":
		program = "gradle"
	default:
		return nil, fmt.Errorf("unknown build tool %q", tool)
	}
	if wrapper {
		program += "w"
		if runtime.GOOS == "windows" {
			if tool == "maven" {
				program += ".cmd"
			} else {
				program += ".bat"
			}
		}
		program = filepath.Join(root, program)
	}
	dir, err := os.MkdirTemp("", "one-lsp-import-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	b := &Build{Root: root, Tool: tool, Fingerprint: buildInputs(root)}
	run := func(args ...string) error {
		cmd := exec.CommandContext(ctx, program, append(slices.Clone(extra), args...)...)
		cmd.Dir = root
		cmd.Stdout, cmd.Stderr = out, out
		return cmd.Run()
	}
	if tool == "gradle" {
		init := filepath.Join(dir, "classpath.gradle")
		file := filepath.Join(dir, "classpath.json")
		if err = os.WriteFile(init, gradleScript, 0600); err != nil {
			return nil, err
		}
		if err = run("--no-daemon", "--no-configuration-cache", "--no-configure-on-demand", "--console=plain", "--init-script", init, "-DoneLsp.export="+file, ":oneLspExportClasspath"); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(read(file), &b.Modules); err != nil {
			return nil, fmt.Errorf("Gradle export: %w", err)
		}
	} else {
		// A relative output file is evaluated separately for every reactor module.
		name := filepath.Base(dir) + ".txt"
		defer visitReports(root, name, func(path string) error { return os.Remove(path) })
		if err = run("-B", "-ntp", "org.apache.maven.plugins:maven-dependency-plugin:3.9.0:list", "-DoutputAbsoluteArtifactFilename=true", "-DoutputEncoding=UTF-8", "-DoutputFile=target/"+name); err != nil {
			return nil, err
		}
		err = visitReports(root, name, func(path string) error {
			m, err := parseMaven(path)
			if err == nil {
				b.Modules = append(b.Modules, m)
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	if len(b.Modules) == 0 {
		return nil, errors.New("no module classpaths exported")
	}
	for _, m := range b.Modules {
		rel, err := filepath.Rel(root, m.Dir)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("module outside workspace: %s", m.Dir)
		}
	}
	if missing := b.result().Missing; len(missing) > 0 {
		return nil, fmt.Errorf("missing build artifact %s", missing[0])
	}
	if b.Fingerprint != buildInputs(root) {
		return nil, errors.New("build files changed during import, retry with a stable build")
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	data, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	if len(data) > 4<<20 {
		return nil, errors.New("classpath export exceeds 4 MiB")
	}
	dest := buildFile(root)
	if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".import-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	closeErr := tmp.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err = os.Rename(tmp.Name(), dest); err != nil {
		return nil, err
	}
	return b, nil
}

func visitReports(root, name string, visit func(string) error) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != root {
			if d.Name() == "target" {
				report := filepath.Join(path, name)
				if info, e := os.Lstat(report); e == nil && info.Mode().IsRegular() {
					if e = visit(report); e != nil {
						return e
					}
				}
				return filepath.SkipDir
			}
			if strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
		}
		return nil
	})
}

var mavenScope = regexp.MustCompile(`^\s*[^:]+:[^:]+:[^:]+:(?:[^:]+:)?[^:]+:(compile|runtime|test|provided|system):`)

func parseMaven(path string) (Module, error) {
	m := Module{Dir: filepath.Dir(filepath.Dir(path))}
	data := read(path)
	if len(data) == 0 {
		return m, fmt.Errorf("empty Maven export %s", path)
	}
	for _, line := range strings.Split(string(data), "\n") {
		idx := mavenScope.FindStringSubmatchIndex(line)
		if idx == nil {
			continue
		}
		scope := line[idx[2]:idx[3]]
		file, _, _ := strings.Cut(line[idx[1]:], " -- module ")
		file = strings.TrimSpace(file)
		if !slices.Contains([]string{".jar", ".aar"}, filepath.Ext(file)) {
			continue
		}
		if scope != "test" && scope != "runtime" {
			m.Main = append(m.Main, file)
		}
		m.Test = append(m.Test, file)
	}
	return m, nil
}
