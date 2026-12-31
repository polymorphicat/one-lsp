package deps

import (
	"crypto/sha1"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/polymorphicat/one-lsp/internal/testjar"
)

func isolated(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	for _, name := range []string{"ONE_LSP_CACHE", "GRADLE_USER_HOME", "MAVEN_REPO_LOCAL"} {
		t.Setenv(name, filepath.Join(base, name))
	}
	root := filepath.Join(base, "project")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	return root
}

func write(t *testing.T, root, file, text string) string {
	t.Helper()
	path := filepath.Join(root, file)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func module(t *testing.T, group, id, version, body string) string {
	t.Helper()
	gav := "<groupId>" + group + "</groupId><artifactId>" + id + "</artifactId><version>" + version + "</version>"
	name := strings.ReplaceAll(group, ".", "/") + "/" + id + "/" + version + "/" + id + "-" + version
	m2 := os.Getenv("MAVEN_REPO_LOCAL")
	write(t, m2, name+".pom", "<project>"+gav+body+"</project>")
	return write(t, m2, name+".jar", "")
}

func TestMavenParentBOMAndExclusions(t *testing.T) {
	root := isolated(t)
	write(t, root, "pom.xml", `<project>
	<groupId>org.test</groupId><artifactId>parent</artifactId><version>2</version><packaging>pom</packaging>
	<properties><bom.version>1</bom.version></properties>
	<dependencyManagement><dependencies>
	  <dependency><groupId>x</groupId><artifactId>bom</artifactId><version>${bom.version}</version><type>pom</type><scope>import</scope></dependency>
	  <dependency><groupId>x</groupId><artifactId>core</artifactId><version>2</version></dependency>
	</dependencies></dependencyManagement></project>`)
	write(t, root, "app/pom.xml", `<project>
	<parent><groupId>org.test</groupId><artifactId>parent</artifactId><version>2</version></parent>
	<artifactId>app</artifactId><dependencies>
	  <dependency><groupId>x</groupId><artifactId>api</artifactId><exclusions>
	    <exclusion><groupId>x</groupId><artifactId>excluded</artifactId></exclusion>
	  </exclusions></dependency>
	</dependencies></project>`)
	module(t, "x", "bom", "1", `<packaging>pom</packaging><dependencyManagement><dependencies>
	  <dependency><groupId>x</groupId><artifactId>api</artifactId><version>3</version></dependency>
	</dependencies></dependencyManagement>`)
	api := module(t, "x", "api", "3", `<dependencies>
	  <dependency><groupId>x</groupId><artifactId>excluded</artifactId><version>1</version></dependency>
	  <dependency><groupId>x</groupId><artifactId>optional</artifactId><version>1</version><optional>true</optional></dependency>
	  <dependency><groupId>x</groupId><artifactId>test-only</artifactId><version>1</version><scope>test</scope></dependency>
	  <dependency><groupId>x</groupId><artifactId>provided</artifactId><version>1</version><scope>provided</scope></dependency>
	  <dependency><groupId>x</groupId><artifactId>core</artifactId><version>1</version></dependency>
	</dependencies>`)
	core := module(t, "x", "core", "2", `<dependencies>
	  <dependency><groupId>x</groupId><artifactId>api</artifactId><version>3</version></dependency>
	</dependencies>`)
	check(t, root, api, core)
}

func check(t *testing.T, root string, jars ...string) {
	t.Helper()
	if got := Resolve(root); !reflect.DeepEqual(got, Result{Jars: jars}) {
		t.Fatalf("expected %q, got %+v", jars, got)
	}
}

func TestGradleCatalogAndCaches(t *testing.T) {
	root := isolated(t)
	write(t, root, "gradle/libs.versions.toml", `[versions]
tools = "1.0"
[libraries]
common-io = {module = "com.demo:io", version.ref = "tools"}
strings-2 = "x:strings:2"
`)
	write(t, root, "gradle.properties", "myVersion=5")
	write(t, root, "app/build.gradle.kts", `
	plugins { id("org.springframework.boot") version "1" }
	dependencies {
	  api(libs.common.io)
	  implementation("x:starter")
	  testImplementation(libs.strings.get2())
	  implementation("x:test:$myVersion")
	  // implementation("missing:ignore:1")
	}`)
	write(t, root, "lib/build.gradle", `
	def ver = "3"
	dependencies {
	  api platform('x:platform:1')
	  implementation 'x:managed'
	  runtimeOnly "x:runtime:${ver}"
	  /* implementation 'missing:ignore:1' */
	}`)
	write(t, root, "build/build.gradle", "api 'missing:ignore:1'")
	local := write(t, root, "app/libs/local.jar", "")
	write(t, root, "app/libs/local-sources.jar", "")
	write(t, root, "target/libs/generated.jar", "")
	module(t, "org.springframework.boot", "spring-boot-dependencies", "1", `<dependencyManagement><dependencies>
	  <dependency><groupId>x</groupId><artifactId>starter</artifactId><version>1</version></dependency>
	</dependencies></dependencyManagement>`)
	module(t, "x", "platform", "1", `<dependencyManagement><dependencies>
	  <dependency><groupId>x</groupId><artifactId>managed</artifactId><version>8</version></dependency>
	</dependencies></dependencyManagement>`)
	base := "caches/modules-2/files-2.1/com.demo/io/1.0/"
	gradle := os.Getenv("GRADLE_USER_HOME")
	api := write(t, gradle, base+"abcd/io-1.0.jar", "")
	write(t, gradle, base+"edcb/io-1.0.pom", "<project/>")
	starter := module(t, "x", "starter", "1", "")
	str := module(t, "x", "strings", "2", "")
	tests := module(t, "x", "test", "5", "")
	managed := module(t, "x", "managed", "8", "")
	runtime := module(t, "x", "runtime", "3", "")
	check(t, root, local, api, starter, str, tests, managed, runtime)
}

func TestOfflineMissingAndMalformedInputs(t *testing.T) {
	root := isolated(t)
	write(t, root, "bad/pom.xml", "<project>")
	write(t, root, "build.gradle", `dependencies {
	  api 'x:missing:1'
	  implementation 'x:../broken:1'
	}`)
	got := Resolve(root)
	if len(got.Jars) != 0 || !reflect.DeepEqual(got.Missing, []string{"x:missing:1"}) || len(got.Errors) < 3 {
		t.Fatalf("expected missing jar and input errors, got %+v", got)
	}
	if _, err := os.Stat(os.Getenv("ONE_LSP_CACHE")); !os.IsNotExist(err) {
		t.Fatal("offline resolution wrote to cache")
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestSyncCacheAndRateLimit(t *testing.T) {
	for _, test := range []struct {
		code  int
		valid bool
	}{{200, true}, {200, false}, {429, false}} {
		t.Run(fmt.Sprint(test.code, test.valid), func(t *testing.T) {
			isolated(t)
			r := localRepository()
			a := artifact{key{GroupID: "com.acme", ArtifactID: "util", Version: "2"}, "jar"}
			r.find(a)
			if test.code == 429 {
				r.find(artifact{a.key, "pom"})
			}
			calls := 0
			r.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.String() != central+"com/acme/util/2/util-2.jar" || !strings.HasPrefix(req.UserAgent(), "one-lsp/") {
					t.Fatalf("unexpected request %v", req)
				}
				header := http.Header{}
				header.Set("X-Checksum-Sha1", fmt.Sprintf("%x", sha1.Sum([]byte("data"))))
				if !test.valid {
					header.Set("X-Checksum-Sha1", "incorrect")
				}
				if test.code == 429 {
					header.Set("Retry-After", "120")
				}
				return &http.Response{StatusCode: test.code, Status: http.StatusText(test.code), Header: header, Body: io.NopCloser(strings.NewReader("data"))}, nil
			})
			if r.fetchPending() != test.valid || calls != 1 || r.stopped != (test.code == 429) {
				t.Fatalf("wrong sync status %+v (%d calls)", r, calls)
			}
			if (localRepository().find(a) != "") != test.valid {
				t.Fatal("only valid downloads should be visible in a fresh session")
			}
		})
	}
}

func TestGradleModulesAndJVMRedirects(t *testing.T) {
	root := isolated(t)
	write(t, root, "gradle.properties", "group=org.demo\nversion=5-SNAPSHOT")
	write(t, root, "settings.gradle.kts", `include(":internal")`)
	write(t, root, "integration/gradle.properties", "lib=5-SNAPSHOT")
	write(t, root, "integration/build.gradle.kts", `
	    val localVersion = property("lib") as String
	    dependencies {
		    api("org.demo:internal:$localVersion")
		    api("x:metadata:1")
		    implementation("x:common:2")
	    }
	`)
	write(t, os.Getenv("GRADLE_USER_HOME"), "caches/modules-2/files-2.1/x/metadata/1/hash/metadata-1.module", `
	{"variants":[
	    {"attributes":{"org.jetbrains.kotlin.platform.type":"js"},"available-at":{"group":"x","module":"js","version":"1"}},
	    {"attributes":{"org.jetbrains.kotlin.platform.type":"jvm"},"available-at":{"group":"x","module":"lib-jvm","version":"1"}}
	]}
	`)
	target := module(t, "x", "lib-jvm", "1", "")
	meta := module(t, "x", "common", "2", "")
	testjar.Write(t, meta, map[string][]byte{
		"META-INF/kotlin-project-structure-metadata.json": []byte(`{"projectStructure":{"variants":[{"name":"jvmApiElements"}]}}`),
	})
	jvm := module(t, "x", "common-jvm", "2", "")
	check(t, root, target, jvm)
}

func TestGradlePluginAliasesBundlesAndKotlin(t *testing.T) {
	root := isolated(t)
	write(t, root, "gradle/libs.versions.toml", `
	[versions]
	boot = "4"
	lang = "2.1"
	[libraries]
	io-core = "x:io:1"
	json = "x:json:3"
	[bundles]
	protocol = ["io-core","json"]
	[plugins]
	boot = {id="org.springframework.boot", version.ref="boot"}
	kotlin-jvm = {id="org.jetbrains.kotlin.jvm", version.ref="lang"}
	`)
	write(t, root, "build.gradle.kts", `
	plugins {
		alias(libs.plugins.boot)
		alias(libs.plugins.kotlin.jvm)
	}
	dependencies {
		implementation(libs.bundles.protocol)
		implementation("x:web")
		testImplementation(kotlin("test"))
	}
	`)
	module(t, "org.springframework.boot", "spring-boot-dependencies", "4", `<dependencyManagement><dependencies>
	  <dependency><groupId>x</groupId><artifactId>web</artifactId><version>7</version></dependency>
	</dependencies></dependencyManagement>`)
	check(t, root, module(t, "x", "io", "1", ""), module(t, "x", "json", "3", ""), module(t, "x", "web", "7", ""), module(t, "org.jetbrains.kotlin", "kotlin-test", "2.1", ""))
}

func TestSyncResolvesDownloadedBOMAndReusesCache(t *testing.T) {
	root := isolated(t)
	write(t, root, "build.gradle", `dependencies {
		implementation platform('test:bom:1')
		implementation 'test:api'
	}`)
	const bom = `<project><dependencyManagement><dependencies>
		<dependency><groupId>test</groupId><artifactId>api</artifactId><version>7</version></dependency>
	</dependencies></dependencyManagement></project>`
	fixtures := map[string]string{
		"test/bom/1/bom-1.pom":      bom,
		"test/api/7/api-7.pom":      "<project/>",
		"test/api/7/api-7.jar":      "example",
		"test/api/7/api-7.jar.sha1": fmt.Sprintf("%x  api-7.jar", sha1.Sum([]byte("example"))),
	}
	r := localRepository()
	r.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		path := strings.TrimPrefix(req.URL.String(), central)
		body, ok := fixtures[path]
		if !ok {
			t.Fatalf("unexpected or repeated download of %s", path)
		}
		delete(fixtures, path)
		h := http.Header{}
		if strings.HasSuffix(path, ".pom") {
			h.Set("X-Checksum-Sha1", fmt.Sprintf("%x", sha1.Sum([]byte(body))))
		}
		r.nextRequest = time.Time{}
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	want := filepath.Join(r.cache, "test/api/7/api-7.jar")
	if got := resolve(root, r, io.Discard); !reflect.DeepEqual(got, Result{Jars: []string{want}}) || len(fixtures) != 0 {
		t.Fatal(got, fixtures)
	}
	check(t, root, want)
}

func TestLatin1POM(t *testing.T) {
	root := isolated(t)
	write(t, root, "pom.xml", `<?xml version="1.0" encoding="ISO-8859-1"?>
	<project><name>Caf`+"\xe9"+`</name><dependencies>
	  <dependency><groupId>x</groupId><artifactId>api</artifactId><version>1</version></dependency>
	</dependencies></project>`)
	check(t, root, module(t, "x", "api", "1", ""))
}

func TestExclusionIsLocalToDependencyPath(t *testing.T) {
	root := isolated(t)
	write(t, root, "pom.xml", `<project><groupId>x</groupId><artifactId>app</artifactId><version>1</version>
	<dependencies>
	  <dependency><groupId>x</groupId><artifactId>left</artifactId><version>1</version><exclusions>
	    <exclusion><groupId>x</groupId><artifactId>leaf</artifactId></exclusion>
	  </exclusions></dependency>
	  <dependency><groupId>x</groupId><artifactId>right</artifactId><version>1</version></dependency>
	</dependencies></project>`)
	const shared = `<dependencies><dependency><groupId>x</groupId><artifactId>shared</artifactId><version>1</version></dependency></dependencies>`
	a := module(t, "x", "left", "1", shared)
	b := module(t, "x", "right", "1", shared)
	c := module(t, "x", "shared", "1", `<dependencies><dependency><groupId>x</groupId><artifactId>leaf</artifactId><version>1</version></dependency></dependencies>`)
	d := module(t, "x", "leaf", "1", shared)
	check(t, root, a, b, c, d)
}

func TestAndroidLibraryPackaging(t *testing.T) {
	root := isolated(t)
	write(t, root, "build.gradle", `androidTestImplementation 'androidx.demo:api:[1.2.0]'`)
	m2 := os.Getenv("MAVEN_REPO_LOCAL")
	name := "androidx/demo/api/1.2.0/api-1.2.0"
	write(t, m2, name+".pom", "<project><packaging>aar</packaging></project>")
	path := write(t, m2, name+".aar", "")
	check(t, root, path)
	a := artifact{key{GroupID: "androidx.demo", ArtifactID: "api", Version: "1.2.0"}, "aar"}
	if a.remoteURL() != googleMaven+name+".aar" {
		t.Fatal(a.remoteURL())
	}
}

func TestManagedExclusionsOnTransitiveEdge(t *testing.T) {
	root := isolated(t)
	write(t, root, "pom.xml", `<project><groupId>local</groupId><artifactId>app</artifactId><version>1</version>
	<dependencyManagement><dependencies>
	  <dependency><groupId>x</groupId><artifactId>b</artifactId><version>1</version>
	  <exclusions><exclusion><groupId>x</groupId><artifactId>c</artifactId></exclusion></exclusions></dependency>
	</dependencies></dependencyManagement>
	<dependencies><dependency><groupId>x</groupId><artifactId>a</artifactId><version>1</version></dependency></dependencies></project>`)
	a := module(t, "x", "a", "1", `<dependencies><dependency><groupId>x</groupId><artifactId>b</artifactId><version>1</version></dependency></dependencies>`)
	b := module(t, "x", "b", "1", `<dependencies><dependency><groupId>x</groupId><artifactId>c</artifactId><version>1</version></dependency></dependencies>`)
	check(t, root, a, b)
}

func TestGradleUnresolvedInput(t *testing.T) {
	for _, tc := range []struct{ src, toml, problem string }{
		{"api(libs.core)", "[libraries", "libs.versions.toml"},
		{"implementation(libs.core)", "", "libs.core"},
		{"implementation(libs.bundles.utils)", "", "libs.bundles.utils"},
		{`api("x:core:${version}")`, "", "unresolved"},
	} {
		root := isolated(t)
		write(t, root, "gradle/libs.versions.toml", tc.toml)
		write(t, root, "build.gradle.kts", tc.src)
		r := localRepository()
		got := resolve(root, r, nil)
		if !strings.Contains(strings.Join(got.Errors, " "), tc.problem) || len(r.pending) > 0 {
			t.Errorf("%s: %+v, queued %v", tc.src, got, r.pending)
		}
	}
}

func TestStandaloneGradleKotlinTest(t *testing.T) {
	root := isolated(t)
	write(t, root, "example/gradle/libs.versions.toml", "[libraries]\nkotlin-test = 'org.jetbrains.kotlin:kotlin-test:2.2.21'")
	write(t, root, "example/build.gradle.kts", "dependencies { testImplementation(libs.kotlin.test) }\ntasks.test { useJUnitPlatform() }")
	write(t, os.Getenv("GRADLE_USER_HOME"), "caches/modules-2/files-2.1/org.jetbrains.kotlin/kotlin-test/2.2.21/hash/kotlin-test-2.2.21.module", `{"variants":[
		{"attributes":{"org.jetbrains.kotlin.platform.type":"jvm"}},
		{"attributes":{"org.jetbrains.kotlin.platform.type":"jvm"},"available-at":{"group":"org.jetbrains.kotlin","module":"kotlin-test-junit","version":"2.2.21"}}
	]}`)
	api := module(t, "org.jetbrains.kotlin", "kotlin-test", "2.2.21", "")
	adapter := module(t, "org.jetbrains.kotlin", "kotlin-test-junit5", "2.2.21", "")
	check(t, root, api, adapter)
	check(t, filepath.Join(root, "example"), api, adapter)
}

func TestSourceArtifactLocations(t *testing.T) {
	root := isolated(t)
	r := localRepository()
	gradle := "io.example/core/1/"
	jar := write(t, r.gradle, gradle+"abc/core-1.jar", "")
	maven := write(t, r.m2, "io/example/core/1/core-1.jar", "")
	local := write(t, root, "libs/core-1.jar", "")
	for _, path := range []string{local, filepath.Join(r.m2, "io/example/core/1/other-1.jar"), filepath.Join(r.gradle, "a/b/c/d/../lib.jar")} {
		if _, ok := r.sourceArtifact(path); ok {
			t.Fatal("unexpected remote lookup", path)
		}
	}
	if SourceArchive(jar) != "" || SourceArchive(maven) != "" {
		t.Fatal("missing sources")
	}
	src := write(t, r.gradle, gradle+"def/core-1-sources.jar", "")
	for _, path := range []string{jar, maven} {
		a, ok := r.sourceArtifact(path)
		if !ok || a.remoteURL() != central+"io/example/core/1/core-1-sources.jar" || SourceArchive(path) != src {
			t.Fatal(path, a, SourceArchive(path))
		}
	}
	cached := write(t, r.cache, "io/example/core/1/core-1-sources.jar", "")
	if SourceArchive(jar) != cached || SourceArchive(local) != "" {
		t.Fatal("incorrect cache binding")
	}
}
