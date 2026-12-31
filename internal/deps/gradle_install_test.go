package deps

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGradleInstallation(t *testing.T) {
	root, cache, prefix := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("GRADLE_HOME", prefix)
	t.Setenv("GRADLE_USER_HOME", cache)
	script := filepath.Join(root, "app", "subproject")
	if err := os.MkdirAll(script, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want, version string) {
		t.Helper()
		if got, v := GradleInstallation(script, root); got != want || v != version {
			t.Fatalf("got (%q, %q), want (%q, %q)", got, v, want, version)
		}
	}
	local := filepath.Join(prefix, "libexec")
	write(filepath.Join(local, "lib/plugins/gradle-testing-jvm-8.12.jar"), "")
	check(local, "8.12")

	const wrapper = "gradle/wrapper/gradle-wrapper.properties"
	write(filepath.Join(root, wrapper), "# gradle\r\ndistributionUrl=https\\://services.gradle.org/distributions/gradle-9.1.0-bin.zip\r\n")
	check("", "") // Do not borrow 8.12 for a project that needs 9.1.0.
	distribution := func(kind string) string {
		dir := filepath.Join(cache, "wrapper/dists/gradle-9.1.0-"+kind, "hash", "gradle-9.1.0")
		write(filepath.Join(dir, "lib/plugins/gradle-testing-jvm-9.1.0.jar"), "")
		return dir
	}
	check(distribution("bin"), "9.1.0")
	check(distribution("all"), "9.1.0") // Prefer same-version sources.
	nested := filepath.Join(root, "app", wrapper)
	write(nested, "distributionUrl=https://example.org/gradle-8.12-bin.zip")
	check(local, "8.12")
	write(nested, "distributionUrl=https://example.org/custom.zip")
	check("", "")
	if got, _ := GradleInstallation(prefix, root); got != "" {
		t.Fatalf("outside of workspace: %q", got)
	}
}
