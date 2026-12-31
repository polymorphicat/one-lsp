package deps

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
)

var gradleDistribution = regexp.MustCompile(`(?m)^\s*distributionUrl\s*[=:]\s*[^\r\n]*/gradle-([0-9]+(?:\.[0-9]+)+(?:-[a-zA-Z0-9-]+)?)-(?:all|bin)\.zip\s*$`)
var gradlePlugin = regexp.MustCompile(`^gradle-testing-jvm-([0-9]+(?:\.[0-9]+)+(?:-[a-zA-Z0-9-]+)?)\.jar$`)

func wrapperVersion(dir string) (string, error) {
	const file = "gradle/wrapper/gradle-wrapper.properties"
	const limit = 64 << 10
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Stat(file)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return "", os.ErrInvalid
	}
	wrapper, err := root.Open(file)
	if err != nil {
		return "", err
	}
	defer wrapper.Close()
	data, err := io.ReadAll(io.LimitReader(wrapper, limit+1))
	if err != nil {
		return "", err
	}
	match := gradleDistribution.FindSubmatch(data)
	if match == nil || len(data) > limit {
		return "", os.ErrInvalid
	}
	return string(match[1]), nil
}

// GradleInstallation locates a local distribution without running a wrapper
// or using a project URL as a download address. A wrapper pins the version,
// even when the user also has a different Gradle on PATH.
func GradleInstallation(root, workspace string) (home, version string) {
	for dir := root; ; dir = filepath.Dir(dir) {
		rel, err := filepath.Rel(workspace, dir)
		if err != nil || !filepath.IsLocal(rel) {
			return "", ""
		}
		pinned, err := wrapperVersion(dir)
		if err == nil {
			version = pinned
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", ""
		}
		if dir == workspace || filepath.Dir(dir) == dir {
			break
		}
	}
	if version != "" {
		user, _ := os.UserHomeDir()
		base := env("GRADLE_USER_HOME", filepath.Join(user, ".gradle"))
		for _, suffix := range []string{"-all", "-bin"} {
			// The -all distribution also contains the implementation sources.
			dir := filepath.Join(base, "wrapper", "dists", "gradle-"+version+suffix)
			entries, _ := os.ReadDir(dir)
			for _, entry := range entries {
				if entry.IsDir() {
					path := filepath.Join(dir, entry.Name(), "gradle-"+version)
					if regular(filepath.Join(path, "lib", "plugins", "gradle-testing-jvm-"+version+".jar")) {
						return path, version
					}
				}
			}
		}
	}
	home = os.Getenv("GRADLE_HOME")
	if home == "" {
		command, err := exec.LookPath("gradle")
		if err != nil {
			return "", ""
		}
		bin, err := filepath.EvalSymlinks(command)
		if err != nil {
			return "", ""
		}
		home = filepath.Dir(filepath.Dir(bin))
	}
	if !filepath.IsAbs(home) {
		return "", ""
	}
	// Homebrew can place bin/gradle at the prefix and the SDK in libexec.
	for _, dir := range []string{home, filepath.Join(home, "libexec")} {
		entries, _ := os.ReadDir(filepath.Join(dir, "lib", "plugins"))
		for _, entry := range entries {
			match := gradlePlugin.FindStringSubmatch(entry.Name())
			if match != nil && (version == "" || version == match[1]) && entry.Type().IsRegular() {
				return dir, match[1]
			}
		}
	}
	return "", ""
}
