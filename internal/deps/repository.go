// Package deps discovers a JVM workspace's navigation classpath without
// evaluating build scripts. Network access requires a sync or an opted-in source request.
package deps

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"deps.dev/util/maven"
)

type key = maven.ProjectKey

type artifact struct {
	key
	ext string
}

var segment = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.+-]*$`)

func valid(k key) bool {
	return segment.MatchString(string(k.GroupID)) && segment.MatchString(string(k.ArtifactID)) && segment.MatchString(string(k.Version)) && !strings.Contains(string(k.GroupID), "..")
}

func (a artifact) relative() string {
	v, id := string(a.Version), string(a.ArtifactID)
	suffix := "." + a.ext
	if a.ext == "sources.jar" {
		suffix = "-sources.jar"
	}
	return strings.ReplaceAll(string(a.GroupID), ".", "/") + "/" + id + "/" + v + "/" + id + "-" + v + suffix
}

type repository struct {
	m2, gradle, cache string
	paths             map[artifact]string
	pending           []artifact
	failed            map[artifact]error
	stopped           bool
	nextRequest       time.Time
	client            *http.Client
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func localRepository() *repository {
	home, _ := os.UserHomeDir()
	cache, _ := os.UserCacheDir()
	return &repository{
		m2:     env("MAVEN_REPO_LOCAL", filepath.Join(home, ".m2", "repository")),
		gradle: filepath.Join(env("GRADLE_USER_HOME", filepath.Join(home, ".gradle")), "caches", "modules-2", "files-2.1"),
		cache:  env("ONE_LSP_CACHE", filepath.Join(cache, "one-lsp", "repository")),
		paths:  map[artifact]string{}, failed: map[artifact]error{},
		client: &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func regular(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

func (r *repository) find(a artifact) string {
	if !valid(a.key) {
		return ""
	}
	if p, ok := r.paths[a]; ok {
		return p
	}
	rel := a.relative()
	for _, base := range []string{r.m2, r.cache} {
		p := filepath.Join(base, rel)
		if regular(p) {
			r.paths[a] = p
			return p
		}
	}
	dir := filepath.Join(r.gradle, string(a.GroupID), string(a.ArtifactID), string(a.Version))
	for _, entry := range entries(dir) {
		if entry.IsDir() {
			p := filepath.Join(dir, entry.Name(), filepath.Base(rel))
			if regular(p) {
				r.paths[a] = p
				return p
			}
		}
	}
	// Wait for packaging metadata before requesting a binary. An AAR or a
	// POM-only dependency has no corresponding JAR on the server.
	pom := artifact{a.key, "pom"}
	if _, pending := r.paths[pom]; (a.ext == "jar" || a.ext == "aar") && pending && r.paths[pom] == "" && r.failed[pom] == nil {
		return ""
	}
	r.paths[a] = ""
	// Central has no local snapshots. A Gradle module descriptor is an
	// optional hint from the local cache, never a required download.
	if a.ext != "module" && !strings.HasSuffix(string(a.Version), "-SNAPSHOT") && !strings.Contains(string(a.Version), "+") {
		r.pending = append(r.pending, a)
	}
	return ""
}

func entries(dir string) []os.DirEntry { v, _ := os.ReadDir(dir); return v }

const central = "https://repo.maven.apache.org/maven2/"
const googleMaven = "https://dl.google.com/dl/android/maven2/"

func (a artifact) remoteURL() string {
	if strings.HasPrefix(string(a.GroupID), "androidx.") {
		return googleMaven + a.relative()
	}
	return central + a.relative()
}

// Sync serializes requests, including checksum lookups. Respect a server
// rate limit for the whole operation, even across resolution rounds.
func (r *repository) download(ctx context.Context, url string, w io.Writer, limit int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "one-lsp/0.3.0 (+https://github.com/polymorphicat/one-lsp)")
	if wait := time.Until(r.nextRequest); wait > 0 {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(wait):
		}
	}
	r.nextRequest = time.Now().Add(400 * time.Millisecond)
	res, err := r.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		retry := res.Header.Get("Retry-After")
		if res.StatusCode == http.StatusTooManyRequests || retry != "" {
			r.stopped = true
			return "", fmt.Errorf("%s: %s, stopping sync (Retry-After: %s)", url, res.Status, retry)
		}
		return "", fmt.Errorf("%s: %s", url, res.Status)
	}
	n, err := io.Copy(w, io.LimitReader(res.Body, limit+1))
	if err != nil {
		return "", err
	}
	if n > limit {
		return "", fmt.Errorf("download exceeds %d bytes", limit)
	}
	return res.Header.Get("X-Checksum-Sha1"), nil
}

// Central publishes SHA-1 headers and sidecars. Check the downloaded bytes before
// atomically publishing a file to our own cache, never to Maven's cache.
func (r *repository) fetch(a artifact) error {
	return r.fetchContext(context.Background(), a)
}

func (r *repository) fetchContext(ctx context.Context, a artifact) error {
	url := a.remoteURL()
	dest := filepath.Join(r.cache, a.relative())
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".part-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha1.New()
	limit := int64(128 << 20)
	if a.ext == "pom" {
		limit = 4 << 20
	} else if a.ext == "sources.jar" {
		limit = 64 << 20
	}
	digest, err := r.download(ctx, url, io.MultiWriter(tmp, h), limit)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if digest == "" {
		var checksum strings.Builder
		if _, err := r.download(ctx, url+".sha1", &checksum, 1024); err != nil {
			return err
		}
		digest = checksum.String()
	}
	fields := strings.Fields(digest)
	if len(fields) == 0 || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), fields[0]) {
		return fmt.Errorf("checksum mismatch: %s", url)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}

func (r *repository) fetchPending() bool {
	changed := false
	for _, a := range r.pending {
		if r.stopped {
			break
		}
		if err := r.fetch(a); err != nil {
			r.failed[a] = err
		} else {
			changed = true
			r.paths[a] = filepath.Join(r.cache, a.relative())
		}
	}
	r.pending = nil
	return changed
}
