package jvm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/jar"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/testjar"
)

func gradleWorkspace(t *testing.T) (*Index, string, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("GRADLE_HOME", t.TempDir())
	t.Setenv("GRADLE_USER_HOME", t.TempDir())
	idx := New()
	idx.SetClasspath(protocol.FileURI(root), jar.New())
	return idx, root, protocol.FileURI(filepath.Join(root, "build.gradle.kts"))
}

func TestGradleTestTaskReceivers(t *testing.T) {
	idx, _, uri := gradleWorkspace(t)
	for _, src := range []string{
		"tasks.test { useJUnitPlatform() }",
		"tasks.test.get().useJUnitPlatform()",
		"tasks.test.configure { this.useJUnitPlatform() }",
		"tasks.withType<Test> { useJUnitPlatform() }",
		"tasks.withType<org.gradle.api.tasks.testing.Test> { useJUnitPlatform() }",
		"tasks.withType<Test>().configureEach { useJUnitPlatform() }",
		"tasks.withType(Test::class.java).all { useJUnitPlatform() }",
		"tasks.withType(Test::class) { useJUnitPlatform() }",
		"tasks.named<Test>(\"test\") { useJUnitPlatform() }",
		"tasks.named<Test>(\"integration\").configure { useJUnitPlatform() }",
		"tasks.register<Test>(\"integration\") { useJUnitPlatform() }",
		"tasks.register(\"integration\", Test::class) { useJUnitPlatform() }",
		"tasks { test { useJUnitPlatform() } }",
		"tasks { withType<Test>().configureEach { useJUnitPlatform() } }",
		"import org.gradle.api.tasks.testing.Test as JvmTest\ntasks.withType<JvmTest> { useJUnitPlatform() }",
	} {
		if err := idx.Update(uri, []byte(src)); err != nil {
			t.Fatal(err)
		}
		hits := idx.Definition(uri, pos(t, src, "use|JUnitPlatform"))
		if len(hits) != 1 || hits[0].URI != gradleRefURI(gradleTest) {
			t.Errorf("missing definition in %q: %v", src, hits)
			continue
		}
		text, ok := idx.ReadClass(hits[0].URI)
		if !ok || !strings.Contains(text, "offline subset") || hits[0].Range.Start != pos(t, text, "void |useJUnitPlatform()") {
			t.Errorf("unexpected signature in %q: %v", src, hits)
		}
	}
}

func TestGradlePlatformOverloads(t *testing.T) {
	idx, _, uri := gradleWorkspace(t)
	src := `tasks.test {
	useJUnitPlatform()
	useJUnitPlatform {
		includeTags("smoke")
		excludeEngines("legacy")
	}
	useJUnitPlatform() { excludeTags("slow") }
	systemProperty("a", "b")
	maxParallelForks = 3
}`
	if err := idx.Update(uri, []byte(src)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ mark, owner, target string }{
		{"|useJUnitPlatform()\n", gradleTest, "void |useJUnitPlatform()"},
		{"|useJUnitPlatform {", gradleTest, "void |useJUnitPlatform(org.gradle.api.Action"},
		{"|useJUnitPlatform() {", gradleTest, "void |useJUnitPlatform(org.gradle.api.Action"},
		{"|includeTags", gradlePlatform, " |includeTags("},
		{"|excludeTags", gradlePlatform, " |excludeTags("},
		{"|excludeEngines", gradlePlatform, " |excludeEngines("},
		{"|systemProperty", gradleTest, " |systemProperty("},
		{"|maxParallelForks", gradleTest, " |getMaxParallelForks("},
	} {
		p := pos(t, src, tc.mark)
		hits := idx.Definition(uri, p)
		if len(hits) != 1 || hits[0].URI != gradleRefURI(tc.owner) {
			t.Errorf("%s definitions=%v", tc.mark, hits)
			continue
		}
		text, _ := idx.ReadClass(hits[0].URI)
		if hits[0].Range.Start != pos(t, text, tc.target) {
			t.Errorf("%s selected wrong overload %v", tc.mark, hits)
		}
		h := idx.Hover(uri, p)
		if h == nil || !strings.Contains(h.Contents, tc.owner) {
			t.Errorf("%s hover %v", tc.mark, h)
		}
	}
	for _, tt := range []struct{ mark, want string }{{"useJUnitP|latform", "useJUnitPlatform"}, {"includeT|ags", "includeTags"}} {
		items := idx.Complete(uri, src, pos(t, src, tt.mark))
		if !slices.ContainsFunc(items, func(item Completion) bool { return item.Label == tt.want }) {
			t.Errorf("no completion %s: %v", tt.want, items)
		}
	}
	if refs := idx.References(uri, pos(t, src, "|useJUnitPlatform {"), false); len(refs) != 2 {
		t.Errorf("references %v", refs)
	}
}

func TestGradleTaskScope(t *testing.T) {
	idx, root, uri := gradleWorkspace(t)
	for _, src := range []string{
		"useJUnitPlatform()",
		"val tasks = Mine()\ntasks.test { useJUnitPlatform() }",
		"fun run(tasks: Mine) { tasks.test { useJUnitPlatform() } }",
		"tasks.withType<Copy> { useJUnitPlatform() }",
		"import demo.Test\ntasks.withType<Test> { useJUnitPlatform() }",
		"other.test { useJUnitPlatform() }",
		"tasks.test.useJUnitPlatform()",
		"other.tasks.test.get().useJUnitPlatform()",
		"val tasks = Mine()\ntasks.test.get().useJUnitPlatform()",
		"tasks.test { other.useJUnitPlatform() }",
		"tasks.test { useJUnitPlatform(1, 2) }",
		"tasks.test { println(\"useJUnitPlatform()\") }",
		"tasks.test { /* useJUnitPlatform() */ }",
		"tasks.test { tasks.withType<Copy> { useJUnitPlatform() } }",
		"tasks.test { }\nuseJUnitPlatform()",
	} {
		if err := idx.Update(uri, []byte(src)); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(uri, pos(t, src, "|useJUnitPlatform")); len(got) != 0 {
			t.Errorf("unexpected %v in %q", got, src)
		}
	}
	src := "tasks.test { useJUnitPlatform() }"
	for _, name := range []string{"Other.kts", "Other.kt"} {
		file := protocol.FileURI(filepath.Join(root, name))
		if err := idx.Update(file, []byte(src)); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(file, pos(t, src, "|useJUnitPlatform")); len(got) != 0 {
			t.Errorf("Gradle leaked to %s: %v", name, got)
		}
	}
	shadow := "tasks.test {\n fun useJUnitPlatform() {}\n useJUnitPlatform()\n}"
	if err := idx.Update(uri, []byte(shadow)); err != nil {
		t.Fatal(err)
	}
	hits := idx.Definition(uri, pos(t, shadow, "\n |useJUnitPlatform()"))
	if len(hits) != 1 || hits[0].URI != uri || hits[0].Range.Start.Line != 1 {
		t.Fatalf("local shadow %v", hits)
	}
	snapshot := workspace(t, map[string]string{uri: src})
	if hits := snapshot.Definition(uri, pos(t, src, "|useJUnitPlatform")); len(hits) != 0 {
		t.Fatal(hits)
	}
}

func TestGradleInstalledTaskAPI(t *testing.T) {
	idx, root, uri := gradleWorkspace(t)
	home := os.Getenv("GRADLE_HOME")
	name := strings.ReplaceAll(gradleTest, ".", "/")
	testjar.Write(t, filepath.Join(home, "lib/plugins/gradle-testing-jvm-8.14.3.jar"), map[string][]byte{name + ".class": testjar.Class(name, "java/lang/Object")})
	src := "tasks.test { getTitle() }"
	if err := idx.Update(uri, []byte(src)); err != nil {
		t.Fatal(err)
	}
	get := func() Location {
		t.Helper()
		hits := idx.Definition(uri, pos(t, src, "|getTitle"))
		if len(hits) != 1 {
			t.Fatal(hits)
		}
		return hits[0]
	}
	hit := get()
	if raw, ok := idx.ReadClass(hit.URI); !ok || !strings.Contains(raw, "gradle-testing-jvm-8.14.3.jar") {
		t.Fatal(raw)
	}
	path := filepath.Join(home, "src/testing-jvm", name+".java")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	java := "package org.gradle.api.tasks.testing;\npublic class Test {\n public String getTitle() { return \"hello\"; }\n}\n"
	if err := os.WriteFile(path, []byte(java), 0600); err != nil {
		t.Fatal(err)
	}
	hit = get()
	if raw, ok := idx.ReadClass(hit.URI); !ok || raw != java || hit.Range.Start != pos(t, java, "|getTitle") {
		t.Fatalf("wrong source %v: %q", hit, raw)
	}
	if size := idx.SignatureBytes(protocol.FileURI(root)); size == 0 {
		t.Fatal("unaccounted Gradle SDK")
	}
	idx.SetClasspath(protocol.FileURI(root), jar.New())
	if _, ok := idx.ReadClass(hit.URI); ok {
		t.Fatal("stale source accessed after reload")
	}
}

func TestGradleTaskNamesUseTheScriptReceiver(t *testing.T) {
	idx, _, uri := gradleWorkspace(t)
	const src = `tasks.register("paint")
tasks.register("print")
fun use() {
    tasks.named("paint") // before
    val tasks = CustomTasks()
    tasks.named("print") // shadowed
    tasks.register("paint") // local
}
fun other(tasks: CustomTasks) {
    tasks.named("print") // parameter
}
tasks.register("batch", Batch::class.java, "paint")
tasks.named("paint") // after
`
	if err := idx.Update(uri, []byte(src)); err != nil {
		t.Fatal(err)
	}
	for _, tag := range []string{"before", "after"} {
		hits := idx.Definition(uri, pos(t, src, `"|paint") // `+tag))
		if len(hits) != 1 || hits[0].URI != uri || hits[0].Range.Start != pos(t, src, `register("|paint`) {
			t.Errorf("%s: expected the script task, got %v", tag, hits)
		}
	}
	for _, mark := range []string{`"|print") // shadowed`, `"|print") // parameter`, `"|paint") // local`, `java, "|paint`} {
		if got := idx.Definition(uri, pos(t, src, mark)); len(got) > 0 {
			t.Errorf("unexpected script binding at %q: %v", mark, got)
		}
	}
}
