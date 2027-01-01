package rust

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The dependency graph can be exercised without linking rust-analyzer.
// A late request through a longer path must revisit an existing crate.
func TestCargoGraphForwardsLateFeatures(t *testing.T) {
	root := t.TempDir()
	f := func(p string) string { return filepath.Join(root, p) }
	manifestFor := func(name, body string) string { return "[package]\nname='" + name + "'\nedition='2021'\n" + body }
	config := map[string]string{
		f("Cargo.toml"):   manifestFor("app", "[dependencies]\na={path='a'}\nb={path='b'}"),
		f("a/Cargo.toml"): manifestFor("a", "[features]\nextra=['dep:c']\n[dependencies]\nc={path='../c',optional=true}"),
		f("b/Cargo.toml"): manifestFor("b", "[dependencies]\na={path='../a',features=['extra']}"),
		f("c/Cargo.toml"): manifestFor("c", ""),
	}
	var paths []string
	for path := range config {
		paths = append(paths, path, filepath.Join(filepath.Dir(path), "src/lib.rs"))
	}
	in, err := collectInputs(root, f("src/lib.rs"), paths, func(path string) ([]byte, error) {
		text, ok := config[path]
		if !ok {
			t.Fatalf("unexpected source read %q", path)
		}
		return []byte(text), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p, reason := in.resolve()
	if reason != "" || len(p.Crates) != 4 {
		t.Fatal(reason, p.Crates)
	}
	for _, k := range p.Crates {
		if k.Name == "a" && slices.Contains(k.Features, "extra") && k.Deps["c"] == "/src/c/src/lib.rs" {
			return
		}
	}
	t.Fatal(p.Crates)
}

func TestStandaloneRustModuleScope(t *testing.T) {
	root := t.TempDir()
	full := func(name string) string { return filepath.Join(root, name) }
	paths := []string{full("src/main.rs"), full("src/api/mod.rs"), full("src/api/detail.rs"), full("other/main.rs"), full("src/dep/Cargo.toml"), full("src/dep/src/lib.rs")}
	for _, target := range []string{"src/main.rs", "src/api/detail.rs"} {
		in, err := collectInputs(root, full(target), paths, func(string) ([]byte, error) { return []byte("[package]\nname='dep'\nversion='0.1.0'"), nil })
		if err != nil {
			t.Fatal(err)
		}
		p, reason := in.resolve()
		if reason != "standaloneRustFile" || len(p.Crates) != 1 || p.Crates[0].Root != "/src/src/main.rs" {
			t.Fatal(p, reason)
		}
		for i, file := range paths {
			if filepath.Ext(file) == ".rs" && in.selected(file) != (i < 3) {
				t.Errorf("%v unexpectedly selected or excluded for %v", file, target)
			}
		}
		in.paths[full("src/lib.rs")] = "/src/src/lib.rs"
		both, _ := in.resolve()
		if len(both.Crates) != 2 || both.Crates[0].Root != "/src/src/lib.rs" || both.Crates[1].Root != "/src/src/main.rs" || len(both.Crates[1].Deps) != 0 {
			t.Fatalf("expected independent entry points for %s, got %+v", target, both.Crates)
		}
	}
}

func featureGraph(t *testing.T, root string, files map[string]string, target string, opts Options) project {
	t.Helper()
	var paths []string
	for name := range files {
		paths = append(paths, filepath.Join(root, name))
	}
	read := func(path string) ([]byte, error) {
		rel, err := filepath.Rel(root, path)
		text, ok := files[filepath.ToSlash(rel)]
		if err != nil || !ok {
			t.Fatalf("read outside project: %q", path)
		}
		return []byte(text), nil
	}
	in, err := collectInputs(root, filepath.Join(root, target), paths, read)
	if err != nil {
		t.Fatal(err)
	}
	in.options = opts
	p, reason := in.resolve()
	if reason != "" {
		t.Fatal(reason)
	}
	var engine Engine
	if err := engine.loadSources(&p, in, read); err != nil {
		t.Fatal(err)
	}
	engine.attachBuildOutputs(&p)
	in.applyWorkspaceCfgs(&p)
	return p
}

func TestCargoMemberFeatureUnionDoesNotDependOnEntry(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"Cargo.toml":       "[workspace]\nmembers=['model','app','other']",
		"model/Cargo.toml": "[package]\nname='model'\n[features]\nnumber=[]",
		"app/Cargo.toml":   "[package]\nname='app'\n[dependencies]\nmodel={path='../model'}",
		"other/Cargo.toml": "[package]\nname='other'\n[dependencies]\nmodel={path='../model',features=['number']}",
		"model/src/lib.rs": "", "app/src/lib.rs": "", "other/src/lib.rs": "",
	}
	for _, tc := range []struct {
		defaults string
		enabled  bool
	}{{"", true}, {"\ndefault-members=['app']", false}} {
		files["Cargo.toml"] = "[workspace]\nmembers=['model','app','other']" + tc.defaults
		for _, target := range []string{"app/src/lib.rs", "model/src/lib.rs"} {
			p := featureGraph(t, root, files, target, Options{})
			var found bool
			for _, k := range p.Crates {
				if k.Name == "other" {
					t.Fatalf("unexpected consumer in normal view: %s", k.Name)
				}
				if k.Name == "model" {
					found = true
					if slices.Contains(k.Features, "number") != tc.enabled {
						t.Fatalf("%s via %s: %v", tc.defaults, target, k.Features)
					}
				}
			}
			if !found {
				t.Fatalf("missing model via %s", target)
			}
		}
	}
}

func TestCargoWorkspaceOptionsAreIndependent(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"Cargo.toml":       "[workspace]\nmembers=['model','other']\nexclude=['hidden']",
		"model/Cargo.toml": "[package]\nname='model'\n[dependencies]\nhelper={path='../helper',optional=true}\nexplicit={path='../explicit',optional=true}\n[features]\nextra=['dep:explicit']\n[dev-dependencies]\ncheck={path='../check'}\n[[example]]\nname='preview'\nrequired-features=['extra']",
		"model/src/lib.rs": "", "model/examples/preview.rs": "", "model/tests/check.rs": "",
		"other/Cargo.toml": "[package]\nname='other'", "other/src/lib.rs": "", "other/tests/sample.rs": "",
		"hidden/Cargo.toml": "[package]\nname='hidden'", "hidden/src/lib.rs": "",
		"helper/Cargo.toml": "[package]\nname='helper'\n[features]\nunused=[]", "helper/src/lib.rs": "",
		"explicit/Cargo.toml": "[package]\nname='explicit'", "explicit/src/lib.rs": "",
		"check/Cargo.toml": "[package]\nname='check'", "check/src/lib.rs": "",
	}
	for _, opts := range []Options{{}, {AllTargets: true}, {AllFeatures: true}, {AllFeatures: true, AllTargets: true}} {
		p := featureGraph(t, root, files, "model/src/lib.rs", opts)
		roots := map[string]crate{}
		for _, k := range p.Crates {
			roots[k.Root] = k
		}
		for path, expected := range map[string]bool{
			"model/src/lib.rs": true, "hidden/src/lib.rs": false, "other/src/lib.rs": opts.AllTargets || opts.AllFeatures,
			"helper/src/lib.rs": opts.AllFeatures, "explicit/src/lib.rs": opts.AllFeatures, "check/src/lib.rs": opts.AllTargets,
			"model/tests/check.rs": opts.AllTargets, "other/tests/sample.rs": opts.AllTargets, "model/examples/preview.rs": opts.AllTargets && opts.AllFeatures,
		} {
			if _, ok := roots["/src/"+path]; ok != expected {
				t.Errorf("%+v: %s present %t, expected %t", opts, path, ok, expected)
			}
		}
		k := roots["/src/model/src/lib.rs"]
		if k.Deps["check"] != "" || slices.Contains(k.Features, "helper") != opts.AllFeatures || slices.Contains(k.Features, "explicit") {
			t.Errorf("%+v: model features or dev dependencies leaked: %+v", opts, k)
		}
		if slices.Contains(roots["/src/helper/src/lib.rs"].Features, "unused") {
			t.Error("all features leaked into a non-member")
		}
		if opts.AllTargets && roots["/src/model/tests/check.rs"].Deps["check"] != "/src/check/src/lib.rs" {
			t.Error("missing development dependency")
		}
	}
}

func TestRustRegistryBudgetKeepsWorkspaceAndDropsWholePackages(t *testing.T) {
	root := t.TempDir()
	local := filepath.Join(root, "src/lib.rs")
	remote := filepath.Join(root, "cache")
	lib := filepath.Join(remote, "src/lib.rs")
	in := &cargoInputs{
		root: root, base: root, target: local, paths: map[string]string{local: "/src/src/lib.rs", lib: "/registry/lib/src/lib.rs"},
		manifests:    map[string]manifest{root: {}, remote: {registry: true}},
		selectedDirs: map[string]bool{root: true, remote: true},
		// A synthetic package accounting result avoids allocating the full limit.
		registry: []registrySources{{dir: remote, files: map[string][]byte{lib: []byte("pub fn remote() {}")}, size: maxSourceBytes}},
	}
	p := project{Crates: []crate{{Root: in.paths[local], Deps: map[string]string{"dep": in.paths[lib]}}, {Root: in.paths[lib]}}}
	var engine Engine
	err := engine.loadSources(&p, in, func(path string) ([]byte, error) {
		if path != local {
			t.Errorf("unexpected read %q", path)
		}
		return []byte("pub fn local() {}"), nil
	})
	if err != nil || len(p.Crates) != 1 || len(p.Crates[0].Deps) != 0 || len(p.Files) != 1 || !engine.Contains(local) || engine.Contains(lib) || engine.reason != "rustDependenciesUnavailable" {
		t.Fatalf("%v %+v %q", err, p, engine.reason)
	}
}

func TestCargoCfgOverridesAreBoundedAndScoped(t *testing.T) {
	for _, invalid := range [][]string{
		{""}, {"!"}, {"!flag", "flag"}, {"x\n"}, {"target_os=\"unix\""}, {"unix"},
		{"feature=\"foo\""}, {"proc_macro"}, {"test"}, {"panic"}, {"debug_assertions=\"yes\""},
		{strings.Repeat("x", 129)}, slices.Repeat([]string{"x"}, 65),
	} {
		if err := (Options{Cfgs: invalid}).Validate(); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	root := t.TempDir()
	files := map[string]string{
		"Cargo.toml": "[package]\nname='viewer'\n[dependencies]\nmodel={path='model'}",
		"build.rs":   `fn main() { println!("cargo::rustc-cfg=old_mode"); println!("cargo::rustc-cfg=keep"); }`,
		"src/lib.rs": "", "src/main.rs": "", "tests/example.rs": "",
		"model/Cargo.toml": "[package]\nname='model'", "model/src/lib.rs": "",
	}
	selection := Options{AllTargets: true, Cfgs: []string{"!old_mode", "active", "active", `backend="local"`, "debug_assertions"}}
	if err := selection.Validate(); err != nil {
		t.Fatal(err)
	}
	p := featureGraph(t, root, files, "src/lib.rs", selection)
	if len(p.Crates) != 4 {
		t.Fatalf("missing target: %+v", p.Crates)
	}
	for _, k := range p.Crates {
		if k.Name == "model" {
			if k.Build != nil {
				t.Errorf("applied workspace cfgs to dependency: %+v", k.Build)
			}
			continue
		}
		if k.Build == nil || !slices.Equal(k.Build.Cfg, []string{"keep", "active", `backend="local"`, "debug_assertions"}) {
			t.Errorf("wrong cfg for %s: %+v", k.Root, k.Build)
		}
	}
}

func TestCargoDependencyFilesExcludeInactiveTargets(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"Cargo.toml":       "[workspace]\nmembers=['app','model']",
		"app/Cargo.toml":   "[package]\nname='app'\n[dependencies]\nmodel={path='../model'}",
		"app/src/lib.rs":   "",
		"model/Cargo.toml": "[package]\nname='model'\n[dependencies]\nbackend={path='../backend'}\n[[example]]\nname='custom'\npath='tools/preview.rs'",
		"model/src/lib.rs": "", "model/src/part.rs": "", "model/src/main.rs": "",
		"model/src/bin/view/main.rs": "", "model/tests/check.rs": "", "model/tools/preview.rs": "",
		"backend/Cargo.toml": "[package]\nname='backend'",
		"backend/src/lib.rs": "", "backend/tests/check.rs": "",
	}
	for _, opts := range []Options{{}, {AllFeatures: true}, {AllTargets: true}, {AllFeatures: true, AllTargets: true}} {
		p := featureGraph(t, root, files, "app/src/lib.rs", opts)
		roots := map[string]bool{}
		for _, k := range p.Crates {
			roots[k.Root] = true
		}
		for _, f := range p.Files {
			if f.Path == "/src/model/src/part.rs" {
				continue
			}
			if !roots[f.Path] {
				t.Errorf("%+v: inactive Cargo entry %s cached as an active source", opts, f.Path)
			}
		}
		if !slices.ContainsFunc(p.Files, func(f source) bool { return f.Path == "/src/model/src/part.rs" }) {
			t.Error("lost a library module")
		}
	}
}
