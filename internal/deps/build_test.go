package deps

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/testjar"
)

func TestMavenClasspathReport(t *testing.T) {
	root := isolated(t)
	report := write(t, root, "lib/target/deps.txt", `
The following files have been resolved:
   org:test:jar:1.0:provided:/lib/a file.jar -- module example.a (auto)
   org:example:jar:tests:1.0:test:/lib/b.jar
   org:android:aar:1.0:compile:/lib/c.aar
   org:package:pom:1.0:compile:/lib/other.pom
`)
	m, err := parseMaven(report)
	if err != nil || m.Dir != filepath.Join(root, "lib") || !slices.Equal(m.Main, []string{"/lib/a file.jar", "/lib/c.aar"}) || !slices.Equal(m.Test, []string{"/lib/a file.jar", "/lib/b.jar", "/lib/c.aar"}) {
		t.Fatal(m, err)
	}
}

func TestBuildSnapshot(t *testing.T) {
	root := isolated(t)
	write(t, root, "build.gradle", "plugins { id 'java' }")
	marker := filepath.Join(root, "executed")
	write(t, root, "gradlew", "#!/bin/sh\ntouch executed\nexit 1\n")
	file := write(t, root, "artifacts/a.jar", "")
	b := Build{Root: root, Tool: "gradle", Fingerprint: buildInputs(root), Modules: []Module{{Dir: root, Main: []string{file}, Test: []string{file}}}}
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	path := buildFile(root)
	write(t, filepath.Dir(path), filepath.Base(path), string(data))
	write(t, root, "build/generated/build.gradle", "ignored")
	if r := Resolve(root); r.Build == nil || !slices.Equal(r.Jars, []string{file}) || regular(marker) {
		t.Fatal(r)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(filepath.Join(root, "gradlew"), 0700); err != nil {
			t.Fatal(err)
		}
		if _, err = Import(context.Background(), root, "gradle", true, nil, io.Discard); err == nil || !regular(marker) {
			t.Fatal("expected wrapper failure", err)
		}
		if Resolve(root).Build == nil {
			t.Fatal("failed import replaced snapshot")
		}
	}
	write(t, root, "gradle/libs.versions.toml", "[libraries]")
	if r := Resolve(root); r.Build != nil || len(r.Errors) == 0 {
		t.Fatal(r)
	}
	if err = Forget(root); err != nil || regular(path) {
		t.Fatal(err)
	}
}

// Opt-in. Run the installed tools against disposable projects. The Maven
// dependency plugin must be cached. No network or third-party projects needed.
func TestNativeBuilds(t *testing.T) {
	if os.Getenv("ONE_LSP_TEST_BUILDS") != "1" {
		t.Skip("set ONE_LSP_TEST_BUILDS=1")
	}
	t.Setenv("ONE_LSP_CACHE", t.TempDir())
	t.Run("mavenProfile", func(t *testing.T) {
		root := t.TempDir()
		lib := filepath.Join(root, "fixtures", "profile.jar")
		testjar.Write(t, lib, map[string][]byte{})
		write(t, root, "pom.xml", `<project>
<modelVersion>4.0.0</modelVersion><groupId>dev</groupId><artifactId>demo</artifactId><version>1</version>
<profiles><profile><id>profile</id><dependencies><dependency>
<groupId>sample</groupId><artifactId>test</artifactId><version>1</version><scope>system</scope>
<systemPath>${project.basedir}/fixtures/profile.jar</systemPath>
</dependency></dependencies></profile></profiles></project>`)
		for _, active := range []bool{false, true} {
			flags := []string{"-o"}
			if active {
				flags = append(flags, "-Pprofile")
			}
			_, err := Import(context.Background(), root, "maven", false, flags, os.Stderr)
			if err != nil {
				t.Fatal(err)
			}
			if r := Resolve(root); r.Build == nil || slices.Contains(r.Jars, lib) != active {
				t.Fatalf("profile=%v %+v", active, r)
			}
		}
	})
	t.Run("gradleModules", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "settings.gradle", "rootProject.name='demo'\ninclude 'first','second'\n")
		for _, version := range []string{"1", "2", "3", "4"} {
			testjar.Write(t, filepath.Join(root, "repo", "sample-"+version+".jar"), map[string][]byte{"lib/Api.class": testjar.Class("lib/Api", "java/lang/Object")})
		}
		write(t, root, "first/build.gradle", "")
		write(t, root, "first/checks/src/Check.java", "class Check {}")
		write(t, root, "second/build.gradle", "")
		write(t, root, "build.gradle", `subprojects {
  apply plugin: "java"
  sourceSets { checks { java.srcDir("checks/src") } }
  repositories { flatDir { dirs rootProject.file('repo') } }
  dependencies {
    implementation "local:sample:1"
    if (project.name == 'second') implementation "local:sample:" + project.property('selected')
    testImplementation "local:sample:3"
    runtimeOnly "local:sample:4"
    checksImplementation "local:sample:4"
  }
}`)
		b, err := Import(context.Background(), root, "gradle", false, []string{"--offline", "--parallel", "-Pselected=2"}, os.Stderr)
		if err != nil {
			t.Fatal(err)
		}
		if len(b.Modules) != 3 {
			t.Fatal(b)
		}
		for _, m := range b.Modules {
			if m.Dir == root {
				continue
			}
			if filepath.Base(m.Dir) == "first" && (len(m.Sets) != 1 || !slices.Contains(m.Sets[0].Dirs, filepath.Join(m.Dir, "checks", "src")) || len(m.Sets[0].Jars) != 1 || !strings.HasSuffix(m.Sets[0].Jars[0], "sample-4.jar")) {
				t.Fatalf("custom source set: %+v", m.Sets)
			}
			v := map[string]string{"first": "1", "second": "2"}[filepath.Base(m.Dir)]
			if len(m.Main) != 1 || len(m.Test) != 1 || !strings.HasSuffix(m.Main[0], "sample-"+v+".jar") || !strings.HasSuffix(m.Test[0], "sample-3.jar") {
				t.Fatal(m)
			}
		}
	})
}
