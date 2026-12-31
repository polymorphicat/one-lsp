package deps

import (
	"context"
	"errors"
	"slices"
	"strings"

	"deps.dev/util/maven"
)

// A request is built exclusively from a classpath archive or a version
// selected by the offline resolver. Import text never becomes a URL.
type SourceRequest struct {
	key
	binary bool
}

func (q SourceRequest) NeedsBinary() bool { return q.binary }

func (q SourceRequest) String() string {
	return q.Name() + ":" + string(q.Version)
}

func allowed(k key, groups []string) bool {
	version := strings.ToUpper(string(k.Version))
	return valid(k) && slices.Contains(groups, string(k.GroupID)) &&
		!strings.Contains(version, "+") && !strings.Contains(version, "SNAPSHOT") &&
		version != "LATEST" && version != "RELEASE"
}

// When the JAR itself is missing, require a unique match in the declared
// dependencies. Several well-known JVM modules use non-matching packages.
func packagePrefix(k key, path string) string {
	group, id := string(k.GroupID), string(k.ArtifactID)
	switch group {
	case "org.jetbrains.kotlin":
		switch id {
		case "kotlin-test-junit", "kotlin-test-junit5", "kotlin-test-testng":
			switch path {
			case "kotlin.test.Test", "kotlin.test.Ignore", "kotlin.test.BeforeTest", "kotlin.test.AfterTest":
				return path
			}
		case "kotlin-test":
			return "kotlin.test"
		case "kotlin-stdlib":
			if !strings.HasPrefix(path, "kotlin.test.") {
				return "kotlin"
			}
		}
		return ""
	case "org.jetbrains.kotlinx":
		if strings.HasPrefix(id, "kotlinx-") {
			name := strings.TrimSuffix(strings.TrimSuffix(id, "-jvm"), "-core")
			return strings.ReplaceAll(name, "-", ".")
		}
	case "org.springframework":
		if id == "spring-webmvc" {
			return "org.springframework.web.servlet"
		}
		if strings.HasPrefix(id, "spring-") {
			return "org.springframework." + strings.TrimPrefix(id, "spring-")
		}
	case "com.google.code.gson":
		if id == "gson" {
			return "com.google.gson"
		}
	case "com.squareup.okio":
		if id == "okio" || id == "okio-jvm" {
			return "okio"
		}
	case "com.squareup.okhttp3":
		if id == "okhttp" || id == "okhttp-jvm" {
			return "okhttp3"
		}
	case "com.google.guava":
		if id == "guava" {
			return "com.google.common"
		}
	}
	return group
}

func PlanSource(binary, path string, missing, groups []string) (SourceRequest, bool) {
	if binary != "" {
		a, ok := localRepository().sourceArtifact(binary)
		return SourceRequest{key: a.key}, ok && allowed(a.key, groups) && SourceArchive(binary) == ""
	}
	var best key
	length := 0
	ambiguous := false
	for _, name := range missing {
		parts := strings.Split(name, ":")
		if len(parts) != 3 {
			continue
		}
		k := key{GroupID: maven.String(parts[0]), ArtifactID: maven.String(parts[1]), Version: maven.String(parts[2])}
		prefix := packagePrefix(k, path)
		if prefix == "" || len(prefix) < length || (path != prefix && !strings.HasPrefix(path, prefix+".")) {
			continue
		}
		if len(prefix) == length {
			ambiguous = ambiguous || best != k
			continue
		}
		best, length, ambiguous = k, len(prefix), false
	}
	return SourceRequest{key: best, binary: true}, !ambiguous && allowed(best, groups)
}

// The download runs off the session loop. Only the normal ordered LSP
// worker will touch the classpath after publication. Keep the binary usable
// if the publisher provides no sources.
func (q SourceRequest) Fetch(ctx context.Context) error {
	return q.fetch(ctx, localRepository())
}

var ErrRateLimited = errors.New("source repository rate limited")

func (q SourceRequest) fetch(ctx context.Context, r *repository) error {
	if !valid(q.key) {
		return errors.New("invalid source coordinate")
	}
	fetch := func(ext string) error {
		a := artifact{q.key, ext}
		if r.find(a) != "" {
			return nil
		}
		err := r.fetchContext(ctx, a)
		if r.stopped {
			return errors.Join(ErrRateLimited, err)
		}
		return err
	}
	if q.binary {
		if err := fetch("jar"); err != nil {
			return err
		}
	}
	return fetch("sources.jar")
}
