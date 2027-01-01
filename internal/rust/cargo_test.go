package rust

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRegistryRequiresLockEdgeAndUnmodifiedSource(t *testing.T) {
	const base = "foo-0.2.1"
	const index = "index.crates.io-1949cf8c6b5b557f"
	home := t.TempDir()
	t.Setenv("CARGO_HOME", home)
	write := func(rel string, b []byte) {
		f := filepath.Join(home, "registry", rel)
		if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	w := tar.NewWriter(z)
	for name, text := range map[string]string{"Cargo.toml": "[package]\nname='foo'\nversion='0.2.1'", "src/lib.rs": "pub fn test(){}"} {
		if err := w.WriteHeader(&tar.Header{Name: base + "/" + name, Size: int64(len(text)), Mode: 0600}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
		write("src/"+index+"/"+base+"/"+name, []byte(text))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	write("cache/"+index+"/"+base+".crate", buf.Bytes())
	pkg := lockedPackage{Name: "foo", Version: "0.2.1", Source: cratesIO, Checksum: fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))}
	l := lockfile{[]lockedPackage{{Name: "app", Version: "1.0.0", Dependencies: []string{"foo 0.2.1"}}, pkg, {Name: "foo", Version: "0.2.2", Source: cratesIO}}}
	var m manifest
	m.Package.Name = "app"
	m.Package.Version = "1.0.0"
	if p, ok := l.resolve(m, "foo", "^0.2"); !ok || p.Version != pkg.Version {
		t.Fatal(p, ok)
	}
	if _, ok := l.resolve(m, "foo", "^0.1"); ok {
		t.Fatal("incompatible version")
	}
	if dir, _, src := readRegistry(pkg, 1024); dir == "" || len(src) != 1 {
		t.Fatal(dir, src)
	}
	// Even a valid local cache entry must be invisible to a revision
	// restricted to the caller's source manifest.
	review := &cargoInputs{options: Options{sourceOnly: true}, budget: 1024}
	if dir := review.registryDir(pkg); dir != "" || len(review.registry) != 0 {
		t.Fatal("unlisted registry package in a review session")
	}
	bad := pkg
	bad.Checksum = fmt.Sprintf("%064d", 0)
	if d, _, _ := readRegistry(bad, 1024); d != "" {
		t.Fatal("invalid archive digest")
	}
	write("src/"+index+"/"+base+"/src/lib.rs", []byte("pub fn fake(){}"))
	if d, _, _ := readRegistry(pkg, 1024); d != "" {
		t.Fatal("modified extracted source")
	}
}

func TestBuildDirectivesRejectDynamicOrPartialOutput(t *testing.T) {
	good := `// generated settings
fn main() {
    println!("cargo:rustc-cfg=available");
    println!(r#"cargo::rustc-cfg=backend="local""#);
    println!("cargo:rustc-env=TEST_VALUE=42");
    println!("cargo:rerun-if-changed=config.toml");
}`
	out := literalBuild(good)
	if out == nil || len(out.Cfg) != 2 || out.Cfg[0] != "available" || out.Cfg[1] != `backend="local"` || out.Env["TEST_VALUE"] != "42" {
		t.Fatalf("bad directives %+v", out)
	}
	for _, unknown := range []string{
		`if false { println!("cargo:rustc-cfg=debug"); }`,
		`println!("cargo:rustc-env=TOKEN={value}");`,
		`println!("cargo:rustc-cfg=target_os=\\"other\\"");`,
		`println!("cargo:rustc-env=OUT_DIR=/tmp");`,
		`println!("cargo:rustc-flags=-Lfoo");`,
		`std::fs::write("unexpected","side effect");`,
		`other();`,
	} {
		if literalBuild(`fn main() { println!("cargo:rustc-cfg=must_not_leak");`+unknown+"}") != nil {
			t.Errorf("accepted incomplete instructions: %s", unknown)
		}
	}
}
