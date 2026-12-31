//go:build rust_analyzer

package rust

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const cargo = "[package]\nversion='0.1.0'\nedition='2021'\nname="

func problems(t *testing.T, e *Engine, path string) ([]string, protocol.Check) {
	t.Helper()
	out, check := e.Query(path, Request{Method: "textDocument/diagnostic"})
	var items []protocol.Diagnostic
	if err := json.Unmarshal(out, &items); err != nil || check.Engine != "rust-analyzer" {
		t.Fatalf("unexpected response %s %v %v", out, check, err)
	}
	var codes []string
	for _, item := range items {
		codes = append(codes, item.Code)
	}
	return codes, check
}

func TestVirtualCargoIsolation(t *testing.T) {
	root := t.TempDir()
	path := func(p string) string { return filepath.Join(root, p) }
	main, lib := path("app/src/main.rs"), path("math/src/lib.rs")
	files := map[string]string{
		path("app/Cargo.toml"):   cargo + "'app'\n[dependencies]\nscale={package='math',path='../math'}",
		path("math/Cargo.toml"):  cargo + "'math'",
		main:                     "fn main(){scale::take(false);}",
		lib:                      "pub fn take(x:i32){}",
		path("other/Cargo.toml"): cargo + "'other'",
		path("other/src/lib.rs"): "// unused",
	}
	var paths []string
	for k := range files {
		paths = append(paths, k)
	}
	paths = append(paths, filepath.Join(root, "..", "private.rs"))
	read := func(p string) ([]byte, error) {
		if p == path("other/src/lib.rs") || files[p] == "" {
			t.Fatalf("unexpected read: %s", p)
		}
		return []byte(files[p]), nil
	}
	var a, b Engine
	for _, e := range []*Engine{&a, &b} {
		if err := e.Load(root, main, paths, read, ""); err != nil {
			t.Fatal(err)
		}
		defer e.Close()
		if e.Status().Files != 2 {
			t.Fatal(e.Status())
		}
		if list, check := problems(t, e, main); !slices.Contains(list, "E0308") || check.State != "incomplete" || check.Reason != "rustStdlibUnavailable" {
			t.Fatal(list, check)
		}
	}
	a.Change(lib, "pub fn take(x:bool){}")
	if list, _ := problems(t, &a, main); slices.Contains(list, "E0308") {
		t.Fatal(list)
	}
	a.Close()
	if a.Status() != nil {
		t.Fatal("closed database is still active")
	}
	if list, _ := problems(t, &b, main); !slices.Contains(list, "E0308") {
		t.Fatal(list)
	}
	b.Change(lib, strings.Repeat(" ", (8<<20)+1))
	if b.Status() != nil {
		t.Fatal("oversized edit left stale types")
	}
}

func TestNoImplicitExternalCrates(t *testing.T) {
	root := t.TempDir()
	main, manifest := filepath.Join(root, "src/main.rs"), filepath.Join(root, "Cargo.toml")
	for _, test := range []struct{ config, reason string }{
		{"\n[dependencies]\nother={path='../outside'}", "rustDependenciesUnavailable"},
		{"\nbuild='generate.rs'", "rustGeneratedCode"},
		{"\n[dependencies]\nother={workspace=true}", "cargoWorkspaceInheritance"},
	} {
		t.Run(test.reason, func(t *testing.T) {
			var engine Engine
			defer engine.Close()
			err := engine.Load(root, main, []string{manifest, main}, func(p string) ([]byte, error) {
				switch p {
				case manifest:
					return []byte(cargo + "'example'" + test.config), nil
				case main:
					return []byte("fn main(){}"), nil
				default:
					return nil, fmt.Errorf("unlisted input %q", p)
				}
			}, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, check := problems(t, &engine, main); check.State != "incomplete" || check.Reason != test.reason {
				t.Fatal(check)
			}
		})
	}
}

func TestCargoWorkspaceFeatures(t *testing.T) {
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, name) }
	files := map[string]string{
		path("Cargo.toml"):      "[workspace]\nmembers=['app','math']\n[workspace.package]\nversion='1.0.0'\nedition='2024'\n[workspace.dependencies]\ncalc={package='math',path='math',features=['enabled'],default-features=false}",
		path("app/Cargo.toml"):  "[package]\nname='app'\nversion.workspace=true\nedition.workspace=true\n[dependencies]\ncalc.workspace=true",
		path("math/Cargo.toml"): cargo + "'math'\n[features]\nenabled=[]\ndefault=['use_bool']\nuse_bool=[]",
		path("app/src/main.rs"): "fn main(){calc::take(false);}",
		path("math/src/lib.rs"): `#[cfg(all(feature="enabled", not(feature="use_bool")))] pub fn take(x:i32){}
#[cfg(feature="use_bool")] pub fn take(x:bool){}`,
	}
	var e Engine
	defer e.Close()
	var paths []string
	for f := range files {
		paths = append(paths, f)
	}
	main := path("app/src/main.rs")
	if err := e.Load(root, main, paths, func(p string) ([]byte, error) { return []byte(files[p]), nil }, ""); err != nil {
		t.Fatal(err)
	}
	if codes, check := problems(t, &e, main); !slices.Contains(codes, "E0308") || check.Reason != "rustStdlibUnavailable" {
		t.Fatal(codes, check)
	}
}

func TestCargoDevelopmentTargets(t *testing.T) {
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, name) }
	files := map[string]string{
		path("Cargo.toml"):           cargo + "'demo'\n[dev-dependencies]\ntools={path='tools'}\n[[test]]\nname='explicit'\npath='checks/special.rs'",
		path("src/lib.rs"):           "pub fn value()->i32{1}",
		path("src/bin/tool/main.rs"): "fn main(){ let a:bool=demo::value(); }",
		path("tools/Cargo.toml"):     cargo + "'tools'",
		path("tools/src/lib.rs"):     "pub fn take(x:i32){}",
		path("tests/regression.rs"):  "#[cfg(test)] fn run(){tools::take(false);}",
		path("checks/special.rs"):    "#[cfg(test)] fn run(){tools::take(false);}",
		path("examples/demo.rs"):     "fn main(){tools::take(false);}",
	}
	var e Engine
	defer e.Close()
	var paths []string
	for f := range files {
		paths = append(paths, f)
	}
	for _, name := range []string{"src/lib.rs", "tests/regression.rs", "checks/special.rs", "examples/demo.rs", "src/bin/tool/main.rs"} {
		f := path(name)
		if err := e.Load(root, f, paths, func(p string) ([]byte, error) { return []byte(files[p]), nil }, ""); err != nil {
			t.Fatal(err)
		}
		dev := !strings.HasPrefix(name, "src/")
		if e.Contains(path("tools/src/lib.rs")) != dev || f != path("tests/regression.rs") && e.Contains(path("tests/regression.rs")) {
			t.Fatalf("wrong graph for %s: %v", name, e.files)
		}
		if codes, check := problems(t, &e, f); slices.Contains(codes, "E0308") != (name != "src/lib.rs") || check.Reason != "rustStdlibUnavailable" {
			t.Fatal(name, codes, check)
		}
		if !dev || !compilerEnabled {
			continue
		}
		for _, k := range e.compiler.crates {
			if k.Kind == "" && k.Deps["tools"] != "" {
				t.Fatal("dev dependency leaked into library", k)
			}
		}
	}
}

func TestCargoIncomingWorkspaceFeatureSelection(t *testing.T) {
	// Only the member patterns are globs, never the checkout directory.
	root := filepath.Join(t.TempDir(), "checkout[2]")
	f := func(name string) string { return filepath.Join(root, name) }
	target := f("lib/src/lib.rs")
	for _, tc := range []struct {
		ws     string
		active bool
	}{
		{"", true},
		{"exclude=['apps/consumer']", false},
		{"default-members=['lib']", false},
		{"default-members=['apps/consumer']", true},
	} {
		files := map[string]string{
			f("Cargo.toml"):               "[workspace]\nmembers=['apps/*','lib','middle']\n" + tc.ws + "\n[workspace.dependencies]\napi={package='lib',path='lib'}",
			f("apps/consumer/Cargo.toml"): cargo + "'consumer'\n[dependencies]\nmiddle={path='../../middle',features=['enabled']}",
			f("middle/Cargo.toml"):        cargo + "'middle'\n[dependencies]\napi={workspace=true,optional=true}\n[features]\nenabled=['api/sync']",
			f("lib/Cargo.toml"):           cargo + "'lib'\n[features]\nsync=[]",
			f("other/Cargo.toml"):         cargo + "'other'\n[dependencies]\nlib={path='../lib',features=['sync']}",
			target: `#[cfg(feature="sync")] fn take(n: i32){}
#[cfg(not(feature="sync"))] fn take(n: bool){}
pub fn main(){take(true);}`,
		}
		var paths []string
		for p := range files {
			paths = append(paths, p)
		}
		var e Engine
		if err := e.Load(root, target, paths, func(p string) ([]byte, error) { return []byte(files[p]), nil }, ""); err != nil {
			t.Fatal(err)
		}
		codes, _ := problems(t, &e, target)
		count := e.Status().Files
		e.Close()
		if count != 1 || slices.Contains(codes, "E0308") != tc.active {
			t.Errorf("settings %q: files=%d diagnostics=%v", tc.ws, count, codes)
		}
	}
}

func TestDevTargetAddsFeaturesToNormalDependency(t *testing.T) {
	root := t.TempDir()
	f := func(name string) string { return filepath.Join(root, name) }
	files := map[string]string{
		f("Cargo.toml"): cargo + `'app'
[dependencies]
helper={path="helper"}
[dev-dependencies]
helper={path="helper",features=["extra"]}`,
		f("helper/Cargo.toml"): cargo + "'helper'\n[features]\nextra=[]",
		f("helper/src/lib.rs"): `#[cfg(feature="extra")] pub fn take(n:i32) {}
#[cfg(not(feature="extra"))] pub fn take(n:bool) {}`,
		f("src/lib.rs"):     "pub fn run(){helper::take(true);}",
		f("tests/check.rs"): "pub fn run(){helper::take(true);}",
	}
	var paths []string
	for path := range files {
		paths = append(paths, path)
	}
	var e Engine
	defer e.Close()
	for _, target := range []string{"src/lib.rs", "tests/check.rs", "src/lib.rs"} {
		if err := e.Load(root, f(target), paths, func(p string) ([]byte, error) { return []byte(files[p]), nil }, ""); err != nil {
			t.Fatal(err)
		}
		codes, check := problems(t, &e, f(target))
		if slices.Contains(codes, "E0308") != (target == "tests/check.rs") || check.Reason != "rustStdlibUnavailable" {
			t.Fatalf("%s: %v %+v", target, codes, check)
		}
	}
}

func TestCargoPlatformAndCfgAgree(t *testing.T) {
	root := t.TempDir()
	f := func(name string) string { return filepath.Join(root, name) }
	target := f("src/lib.rs")
	files := map[string]string{
		f("Cargo.toml"): cargo + `'app'
[target.'cfg(all(any(unix,windows),not(target_os="none")))'.dependencies]
math={path='math', features=['selected']}
[target.'cfg(target_os="none")'.dependencies]
math={path='absent'}`,
		f("math/Cargo.toml"): cargo + "'math'\n[features]\nselected=[]",
		f("math/src/lib.rs"): `#[cfg(all(feature="selected",target_has_atomic="ptr"))] pub fn take(n:i32){}`,
		target:               `pub fn run(){math::take(false);}`,
	}
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	var e Engine
	defer e.Close()
	if err := e.Load(root, target, paths, func(p string) ([]byte, error) { return []byte(files[p]), nil }, ""); err != nil {
		t.Fatal(err)
	}
	if codes, check := problems(t, &e, target); !slices.Contains(codes, "E0308") || check.Reason != "rustStdlibUnavailable" {
		t.Fatal(codes, check)
	}
	if _, valid := matchTarget("cfg(any("); valid {
		t.Fatal("invalid cfg accepted")
	}
	if enabled, valid := matchTarget("cfg(any())"); !valid || enabled {
		t.Fatal("empty disjunction")
	}
}

func TestCargoBuildOverlayInvalidatesGraph(t *testing.T) {
	root := t.TempDir()
	f := func(name string) string { return filepath.Join(root, name) }
	target, build := f("src/lib.rs"), f("custom.rs")
	files := map[string]string{
		f("Cargo.toml"): cargo + "'demo'\nbuild='custom.rs'",
		target: `#[cfg(all(works, mode = "local"))] fn take(n:i32){}
#[cfg(not(all(works, mode = "local")))] fn take(n:bool){}
pub fn run(){take(true);}`,
	}
	paths := []string{f("Cargo.toml"), target, build}
	read := func(p string) ([]byte, error) { return []byte(files[p]), nil }
	var e Engine
	defer e.Close()
	for _, tc := range []struct {
		script string
		bad    bool
		reason string
	}{
		{`fn main(){println!("cargo::rustc-cfg=works"); println!("cargo:rustc-cfg=mode=\"local\"");}`, true, "rustStdlibUnavailable"},
		{`fn main(){}`, false, "rustStdlibUnavailable"},
		{`fn main(){println!("cargo::rustc-cfg=works"); println!(r#"cargo:rustc-cfg=mode="local""#); other();}`, false, "rustGeneratedCode"},
	} {
		e.Change(build, tc.script)
		if e.Contains(target) {
			t.Fatal("changed build script kept old graph")
		}
		files[build] = tc.script
		if err := e.Load(root, target, paths, read, ""); err != nil {
			t.Fatal(err)
		}
		if codes, check := problems(t, &e, target); slices.Contains(codes, "E0308") != tc.bad || check.Reason != tc.reason {
			t.Errorf("script %q: %v %+v", tc.script, codes, check)
		}
	}
}

func TestFailedLoadReleasesPartialGraph(t *testing.T) {
	root := t.TempDir()
	paths := make([]string, 4097)
	for i := range paths {
		paths[i] = filepath.Join(root, fmt.Sprintf("%04d.rs", i))
	}
	var e Engine
	defer e.Close()
	err := e.Load(root, paths[0], paths, func(string) ([]byte, error) { return []byte("fn run(){}"), nil }, "")
	if err == nil || e.Contains(paths[0]) || e.Status() != nil || len(e.files) != 0 || e.bytes != 0 {
		t.Fatalf("failed project retained %d files, %d bytes, err=%v", len(e.files), e.bytes, err)
	}
}

func TestRustUnchangedOpensAndOverlayReversion(t *testing.T) {
	root := t.TempDir()
	target, build := filepath.Join(root, "src/lib.rs"), filepath.Join(root, "build.rs")
	files := map[string]string{target: "fn run() {}", build: "fn main() {}", filepath.Join(root, "Cargo.toml"): cargo + "'demo'"}
	paths := []string{target, build, filepath.Join(root, "Cargo.toml")}
	var e Engine
	if err := e.Load(root, target, paths, func(p string) ([]byte, error) { return []byte(files[p]), nil }, ""); err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.Change(target, files[target])
	e.Change(build, files[build])
	if e.Status() == nil || len(e.changed) != 0 {
		t.Fatal("unchanged open invalidated Rust graph")
	}
	e.Change(target, "fn run(){ let _: bool = 7; }")
	if codes, _ := problems(t, &e, target); !slices.Contains(codes, "E0308") {
		t.Fatalf("missing type error: %v", codes)
	}
	e.Change(target, files[target])
	if codes, _ := problems(t, &e, target); slices.Contains(codes, "E0308") {
		t.Fatalf("stale type error: %v", codes)
	}
	e.Change(build, "fn main() { let _ = 7; }")
	if e.Status() != nil {
		t.Fatal("changed build script retained the previous graph")
	}
}

func TestProcMacroSDKUsesTheCorrectExternPrelude(t *testing.T) {
	root, sdk := t.TempDir(), t.TempDir()
	for _, name := range []string{"core", "alloc", "std", "proc_macro"} {
		dir := filepath.Join(sdk, name, "src")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		var code string
		if name == "proc_macro" {
			code = "pub struct TokenStream;"
		}
		if err := os.WriteFile(filepath.Join(dir, "lib.rs"), []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
	}
	app, derive := filepath.Join(root, "src/lib.rs"), filepath.Join(root, "derive/src/lib.rs")
	const text = "pub fn api(_: proc_macro::TokenStream) {}"
	files := map[string]string{
		filepath.Join(root, "Cargo.toml"):        cargo + "'app'\n[dependencies]\nderive={path='derive'}",
		filepath.Join(root, "derive/Cargo.toml"): cargo + "'derive'\n[lib]\nproc-macro=true",
		app:                                      text, derive: text,
	}
	var paths []string
	for path := range files {
		paths = append(paths, path)
	}
	var e Engine
	defer e.Close()
	if err := e.Load(root, app, paths, func(path string) ([]byte, error) { return []byte(files[path]), nil }, sdk); err != nil {
		t.Fatal(err)
	}
	check := func(path string, want bool) {
		t.Helper()
		raw, state := e.Query(path, Request{Method: "textDocument/definition", Position: protocol.Position{Character: uint32(strings.Index(text, "TokenStream"))}})
		var hits []protocol.Location
		if err := json.Unmarshal(raw, &hits); err != nil {
			t.Fatalf("definition (%+v): %v", state, err)
		}
		if (!want && len(hits) != 0) || (want && (len(hits) != 1 || hits[0].URI != protocol.FileURI(filepath.Join(sdk, "proc_macro/src/lib.rs")))) {
			t.Fatalf("unexpected SDK visibility for %s: %s", path, raw)
		}
	}
	check(derive, true)
	check(app, false)
}

func TestSDKVendorVisibleOnlyThroughPublicSDK(t *testing.T) {
	sdk, root := sdkFixture(t), t.TempDir()
	main, manifest := filepath.Join(root, "src/lib.rs"), filepath.Join(root, "Cargo.toml")
	lines := []string{"pub fn via_sdk() { std::lookup(); }", "pub fn direct() { table::index::lookup(); }"}
	files := map[string]string{main: strings.Join(lines, "\n"), manifest: cargo + "'app'"}
	var e Engine
	defer e.Close()
	if err := e.Load(root, main, []string{main, manifest}, func(p string) ([]byte, error) { return []byte(files[p]), nil }, sdk); err != nil {
		t.Fatal(err)
	}
	for i, line := range lines {
		pos := protocol.Position{Line: uint32(i), Character: uint32(strings.Index(line, "lookup"))}
		raw, check := e.Query(main, Request{Method: "textDocument/definition", Position: pos})
		var hits []protocol.Location
		if err := json.Unmarshal(raw, &hits); err != nil {
			t.Fatalf("%s: %v (%+v)", line, err, check)
		}
		if i == 0 {
			want := protocol.FileURI(filepath.Join(sdk, sdkPrivateDir, "src/index.rs"))
			if len(hits) != 1 || hits[0].URI != want {
				t.Errorf("public re-export: want %s, got %s", want, raw)
			}
		} else if len(hits) != 0 {
			t.Errorf("private dependency visible from workspace: %s", raw)
		}
	}
}

// HashMap accepts a borrowed key Q, with K: Borrow<Q>. Inferring the
// conversion through that bound requires the SDK's private backing table.
func TestBorrowedKeyConversionResolvesAcrossModules(t *testing.T) {
	sdk := SDK()
	if _, err := os.Stat(filepath.Join(sdk, "vendor")); err != nil {
		t.Skip("rust-src with vendored dependencies unavailable")
	}
	root := t.TempDir()
	lib, key, manifest := filepath.Join(root, "src/lib.rs"), filepath.Join(root, "src/key.rs"), filepath.Join(root, "Cargo.toml")
	lines := []string{
		"mod key;",
		"pub fn check(map: std::collections::HashMap<key::Key, u8>, n: u32) {",
		"    let _: key::Key = n.into();",
		"    map.contains_key(&n.into());",
		"    let _ = n.into();",
		"}",
	}
	files := map[string]string{
		manifest: cargo + "'app'",
		lib:      strings.Join(lines, "\n"),
		key: `#[derive(PartialEq, Eq, Hash)] pub struct Key(u32);
impl From<u32> for Key { fn from(n: u32) -> Self { Self(n) } }`,
	}
	var e Engine
	defer e.Close()
	if err := e.Load(root, lib, []string{lib, key, manifest}, func(p string) ([]byte, error) { return []byte(files[p]), nil }, sdk); err != nil {
		t.Fatal(err)
	}
	query := func(line int, method string) []protocol.Location {
		t.Helper()
		pos := protocol.Position{Line: uint32(line), Character: uint32(strings.Index(lines[line], "into"))}
		raw, state := e.Query(lib, Request{Method: "textDocument/" + method, Position: pos})
		var hits []protocol.Location
		if err := json.Unmarshal(raw, &hits); err != nil {
			t.Fatalf("%s: %v (%+v)", method, err, state)
		}
		return hits
	}
	if defs := query(3, "definition"); len(defs) != 1 || defs[0].URI != protocol.FileURI(key) || defs[0].Range.Start.Line != 1 {
		t.Fatalf("borrowed key conversion: %v", defs)
	}
	var local []uint32
	for _, hit := range query(2, "references") {
		if hit.URI == protocol.FileURI(lib) {
			local = append(local, hit.Range.Start.Line)
		}
	}
	if !slices.Equal(local, []uint32{2, 3}) {
		t.Fatalf("typed and borrowed conversions only: %v", local)
	}
}

func TestRustSuspendedGraphRequiresUnchangedWorkspace(t *testing.T) {
	root := t.TempDir()
	lib := filepath.Join(root, "src/lib.rs")
	model := filepath.Join(root, "src/model.rs")
	manifest := filepath.Join(root, "Cargo.toml")
	lock := filepath.Join(root, "Cargo.lock")
	files := map[string]string{lib: "mod model;", model: "pub struct Value;", manifest: cargo + "'app'", lock: "version = 4"}
	read := func(path string) ([]byte, error) { return []byte(files[path]), nil }
	var e Engine
	defer e.Close()
	load := func() {
		t.Helper()
		if err := e.Load(root, lib, []string{lib, model, manifest, lock}, read, ""); err != nil {
			t.Fatal(err)
		}
	}
	load()
	active := e.db.ptr
	if !e.Suspend(lib, []byte(files[lib]), time.Minute) || e.Status() != nil || e.Contains(lib) {
		t.Fatal("closed graph still active")
	}
	e.Resume(model, read)
	if e.db.ptr != active || !e.Contains(model) || e.PendingClose() != nil {
		t.Fatal("unchanged graph not reused")
	}
	if e.Suspend(lib, []byte("different"), time.Minute) {
		t.Fatal("kept a changed buffer")
	}
	for _, path := range []string{model, manifest, lock} {
		load()
		if !e.Suspend(lib, []byte(files[lib]), time.Minute) {
			t.Fatal("cannot suspend clean graph")
		}
		files[path] += " "
		e.Resume(lib, read)
		if e.db.active() || e.PendingClose() != nil {
			t.Fatalf("stale graph after change to %s", path)
		}
	}
	load()
	if !e.Suspend(lib, []byte(files[lib]), time.Minute) {
		t.Fatal("cannot suspend clean graph")
	}
	expired := make(chan time.Time)
	close(expired)
	e.pendingClose = expired
	e.Resume(lib, read)
	if e.db.active() {
		t.Fatal("expired graph retained")
	}
}
