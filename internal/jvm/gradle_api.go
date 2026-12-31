package jvm

import (
	"container/list"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/deps"
	"github.com/polymorphicat/one-lsp/internal/jar"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Resolve only when a Gradle script actually needs a task API. In particular,
// snapshots do not bind a workspace classpath and never inspect the local SDK.
func (project *library) gradleLibrary(f *file) *library {
	dir := filepath.Dir(protocol.FilePath(f.uri))
	if lib := project.gradleDirs[dir]; lib != nil {
		return lib
	}
	if project.gradleDirs == nil {
		project.gradleDirs = map[string]*library{}
		project.gradleHomes = map[string]*library{}
	}
	home, version := deps.GradleInstallation(dir, protocol.FilePath(project.root))
	if lib := project.gradleHomes[home]; lib != nil {
		project.gradleDirs[dir] = lib
		return lib
	}
	lib := &library{root: project.root, classes: jar.New(), cache: map[string]*list.Element{},
		libraryCache: project.libraryCache, gradleHome: home}
	if home != "" {
		for _, plugin := range []string{"gradle-testing-jvm", "gradle-testing-base"} {
			path := filepath.Join(home, "lib", "plugins", plugin+"-"+version+".jar")
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() <= 32<<20 {
				_ = lib.classes.Add(path)
			}
		}
	}
	lib.reference = !lib.classes.Has(gradleTest)
	project.gradleBytes += lib.classes.IndexBytes()
	project.gradleDirs[dir], project.gradleHomes[home] = lib, lib
	return lib
}

const gradleRef = "Gradle API reference (offline subset, version unspecified)"

func gradleRefURI(name string) string {
	return "one-lsp:/gradle-api/" + strings.ReplaceAll(name, ".", "/") + ".java"
}

// A script such as examples/kotlin/build.gradle.kts may have neither a
// wrapper nor a local Gradle installation. Keep the portable public API
// subset explicit and distinguish it from versioned bytecode and source.
func gradleReference(name string) (jar.Class, bool) {
	c := jar.Class{Name: name}
	switch name {
	case gradleTest:
		for _, config := range []struct{ method, options string }{
			{"useJUnitPlatform", gradlePlatform},
			{"useJUnit", "org.gradle.api.tasks.testing.junit.JUnitOptions"},
			{"useTestNG", "org.gradle.api.tasks.testing.testng.TestNGOptions"},
		} {
			c.Members = append(c.Members,
				jar.Member{Name: config.method, Type: "void", Params: []string{}},
				jar.Member{Name: config.method, Type: "void", Params: []string{"org.gradle.api.Action"},
					GenericParams: []string{"org.gradle.api.Action<? super " + config.options + ">"}})
		}
		c.Members = append(c.Members,
			jar.Member{Name: "getMaxParallelForks", Type: "int", Params: []string{}},
			jar.Member{Name: "setMaxParallelForks", Type: "void", Params: []string{"int"}},
			jar.Member{Name: "systemProperty", Type: name, Params: []string{"java.lang.String", "java.lang.Object"}},
			jar.Member{Name: "jvmArgs", Type: name, Params: []string{"java.lang.Object[]"}, Varargs: true})
	case gradlePlatform:
		for _, method := range []string{"includeTags", "excludeTags", "includeEngines", "excludeEngines"} {
			c.Members = append(c.Members, jar.Member{Name: method, Type: name, Params: []string{"java.lang.String[]"}, Varargs: true})
		}
	default:
		return jar.Class{}, false
	}
	return c, true
}

func (lib *library) visitSources(name, filename string, visit func([]byte) bool) bool {
	if lib.reference {
		return true
	}
	if lib.gradleHome != "" && gradleTaskType(name) {
		module := "testing-jvm"
		if name == gradleAbstractTest {
			module = "testing-base"
		}
		// Gradle -all uses src/<module>/<package>/<class>.java. Derive the
		// path from the known API type, never from an incoming URI.
		path := filepath.Join("src", module, strings.ReplaceAll(name, ".", "/")+".java")
		if src, err := os.OpenInRoot(lib.gradleHome, path); err == nil {
			defer src.Close()
			if fi, err := src.Stat(); err == nil && fi.Mode().IsRegular() && fi.Size() <= 1<<20 {
				data, err := io.ReadAll(io.LimitReader(src, 1<<20+1))
				if err == nil && len(data) <= 1<<20 && utf8.Valid(data) && visit(data) {
					return true
				}
			}
		}
	}
	return lib.classes.VisitSources(name, filename, visit)
}
