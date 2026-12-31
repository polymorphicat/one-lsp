//go:build rustc_driver && rust_analyzer

package rust

import (
	"strings"
	"testing"
)

func TestBorrowDriver(t *testing.T) {
	for _, test := range []struct{ body, code string }{
		{"let s=String::new();drop(s);drop(s);", "E0382"},
		{"let mut n=0;let x=&mut n;let y=&mut n;*x=4;*y=5;", "E0499"},
		{"let x; {let y=0;x=&y;} let _=*x;", "E0597"},
		{"let mut n=0;let x=&n; n=1;let _=*x;", "E0506"},
		{"let mut n=0;let x=&mut n;*x=1;let y=&mut n;*y=2;", ""},
	} {
		b := runCompiler([]byte("/src/main.rs\x002021\x00test\x00bin\x00\x00\x00\x00\x00/src/main.rs\x00fn main(){" + test.body + "}\x00"))
		if b == nil || test.code != "" && !strings.Contains(string(b), test.code) || test.code == "" && len(b) > 0 {
			t.Fatalf("expected %s, got %.240s", test.code, b)
		}
	}
}

func TestRegionInferenceAndCompilerOverlays(t *testing.T) {
	const file = "/src/lib.rs"
	p := newCompilerProject(&project{Files: []source{{Path: file, Text: "pub fn bad<'a,'b>(x:&'a str)->&'b str{x}"}}, Crates: []crate{{Root: file, Edition: "2021", Name: "demo"}}})
	if list, state := p.check(file); len(list) == 0 || state != "rustc" {
		t.Fatal(list, state)
	}
	p.update(file, "pub fn good<'a>(x:&'a str)->&'a str{x}")
	if list, state := p.check(file); len(list) != 0 || state != "rustc" {
		t.Fatal(list, state)
	}
	p.update(file, `pub fn version(){ let _ = option_env /* version */ !("CARGO_PKG_VERSION"); }`)
	if list, state := p.check(file); len(list) != 0 || state != "unsupportedInput" {
		t.Fatal(list, state)
	}
	p.update(file, `pub const EXAMPLE: &str = "env!"; // env`)
	if list, state := p.check(file); len(list) != 0 || state != "rustc" {
		t.Fatal(list, state)
	}
}

func TestBuildCfgInBorrowDriver(t *testing.T) {
	const file = "/src/lib.rs"
	p := newCompilerProject(&project{
		Files:  []source{{Path: file, Text: `#[cfg(all(active,feature="flag"))] pub fn moves(){let s=String::new();drop(s);drop(s);}`}},
		Crates: []crate{{Name: "demo", Root: file, Edition: "2021", Features: []string{"flag"}, Build: &buildOutput{Cfg: []string{"active"}}}},
	})
	if list, state := p.check(file); state != "rustc" || len(list) != 1 || list[0].Code != "E0382" {
		t.Fatal(list, state)
	}
}

func TestTestHarnessBorrow(t *testing.T) {
	const file = "/src/tests/sample.rs"
	p := newCompilerProject(&project{
		Files:  []source{{Path: file, Text: "#[cfg(test)] #[test] fn moves(){let s=String::from(\"x\"); drop(s); drop(s);}"}},
		Crates: []crate{{Name: "sample", Root: file, Edition: "2024", Kind: "test"}},
	})
	if list, state := p.check(file); state != "rustc" || len(list) != 1 || list[0].Code != "E0382" {
		t.Fatal(list, state)
	}
}

func TestBorrowDriverWorkspaceDebugAssertions(t *testing.T) {
	const file = "/src/lib.rs"
	for _, enabled := range []bool{true, false} {
		cfg := &buildOutput{}
		if enabled {
			cfg.Cfg = []string{"debug_assertions"}
		}
		p := newCompilerProject(&project{
			Files:  []source{{Path: file, Text: `#[cfg(debug_assertions)] pub fn moves(){let s=String::new();drop(s);drop(s);}`}},
			Crates: []crate{{Name: "demo", Root: file, Edition: "2021", Build: cfg}},
		})
		list, state := p.check(file)
		if state != "rustc" || (enabled && (len(list) != 1 || list[0].Code != "E0382")) || (!enabled && len(list) != 0) {
			t.Fatalf("debug_assertions=%v: %s %+v", enabled, state, list)
		}
	}
}
