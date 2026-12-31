package deps

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"deps.dev/util/maven"
)

// Only infer download coordinates from exact repository paths. A local
// lib/foo-1.jar alone is not evidence of any group or published artifact.
func (r *repository) sourceArtifact(binary string) (artifact, bool) {
	for _, base := range []string{r.gradle, r.m2, r.cache} {
		rel, err := filepath.Rel(base, binary)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if base == r.gradle {
			if len(parts) != 5 {
				continue
			}
			parts = parts[:3] // exclude content hash and filename
		} else {
			if len(parts) < 4 {
				continue
			}
			parts = parts[:len(parts)-1]
		}
		n := len(parts)
		k := key{GroupID: maven.String(strings.Join(parts[:n-2], ".")), ArtifactID: maven.String(parts[n-2]), Version: maven.String(parts[n-1])}
		if valid(k) && filepath.Base(binary) == filepath.Base(artifact{k, "jar"}.relative()) {
			return artifact{k, "sources.jar"}, true
		}
	}
	return artifact{}, false
}

// Look next to local libraries first, then in the configured repositories.
// Gradle keeps each classifier in a different content-hash directory.
func SourceArchive(binary string) string {
	path := strings.TrimSuffix(binary, filepath.Ext(binary)) + "-sources.jar"
	if _, err := os.Lstat(path); err == nil {
		return path
	}
	r := localRepository()
	if a, ok := r.sourceArtifact(binary); ok {
		return r.find(a)
	}
	return ""
}

// SyncSources is explicit, like Sync. A build snapshot, when available,
// determines the actual selected versions. Source classifiers are optional.
func SyncSources(root string, progress io.Writer) Result {
	if progress == nil {
		progress = io.Discard
	}
	r := localRepository()
	var result Result
	if b, _ := imported(root); b != nil {
		result = b.result()
	} else {
		result = resolve(root, r, progress)
	}
	for _, path := range result.Jars {
		if r.stopped {
			break
		}
		a, ok := r.sourceArtifact(path)
		if !ok || strings.HasSuffix(string(a.Version), "-SNAPSHOT") || r.find(a) != "" {
			continue
		}
		fmt.Fprintln(progress, "Fetching", a.relative())
		if err := r.fetch(a); err != nil {
			fmt.Fprintln(progress, "Source unavailable, using signatures:", err)
		} else {
			r.paths[a] = filepath.Join(r.cache, a.relative())
		}
	}
	return result
}
