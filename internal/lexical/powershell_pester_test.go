package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPowerShellRecoveryBeforeDamagedTail(t *testing.T) {
	const caller = "file:///src/test/driver.ps1"
	const lib = "file:///src/lib/Brush.Commands.ps1"
	const code = `. $PSScriptRoot\..\lib\Brush.Commands.ps1
New-Module -ScriptBlock { . ./missing.ps1 }
Check "palette" { $result = Mix_ 1; Paint-Ink -Color $result }
`
	const prefix = `function Mix_ ($color) { $color }
# a separate command
function Paint-Ink ($color) { Mix_ $color }
`
	// A pair of script-block defaults triggers whole-program error recovery
	// in the grammar. Keep diagnostics, and never export a nested command.
	const tail = `function Late {
    param ($x = {}, $y = {})
    process { $x }
}
`
	idx := namespaceProject(t, map[string]string{caller: code}, true)
	original := idx.DiskFile(caller)
	for _, tc := range []struct {
		decl    string
		visible bool
	}{
		{prefix, true},
		{"", false},
		{"function Outer {\n" + prefix, false},
		{"if ($enabled) {\n" + prefix + "}\n", false},
		{"\n" + prefix, true},
	} {
		if err := idx.Update(lib, []byte(tc.decl+tail+tail)); err != nil || !idx.Partial(lib) {
			t.Fatalf("expected partial parse, got %v %v", err, idx.Problems(lib))
		}
		for _, key := range []string{"Mix_", "Paint-Ink"} {
			at := renamePosition(strings.Split(code, key)[0])
			got := idx.PowerShellImplementation(caller, at)
			if !tc.visible {
				if len(got) != 0 {
					t.Errorf("stale %s body after edit: %v", key, got)
				}
				continue
			}
			want := renamePosition(strings.Split(tc.decl, key)[0])
			if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != want {
				t.Errorf("%s: expected recovered function at %v, got %v", key, want, got)
			}
		}
	}
	if original != idx.DiskFile(caller) {
		t.Fatal("recovery reparsed the caller")
	}
}

func TestPowerShellPesterBeforeAll(t *testing.T) {
	const caller = "file:///src/test/Colors.Tests.ps1"
	const lib = "file:///src/lib/Brush.Commands.ps1"
	const body = "function Paint-Ink ($Color) { $Color }\n"
	const code = `BeforeAll {
    . $PSScriptRoot\..\lib\Brush.Commands.ps1
}
Describe "paint" {
    It "chooses a shade" -TestCases @(@{ Color = "red" }) {
        Paint-Ink -Color $Color | Should -Be 'red'
    }
    Context "another shade" { It "paints" { paint-ink blue } }
    Paint-Ink green
}
Paint-Ink black
`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{
			caller: code, lib: body, "file:///src/unrelated.ps1": body,
		}, cached)
		original := idx.DiskFile(caller)
		at := protocol.Position{Line: 5, Character: 8}
		if idx.ScopeAt(protocol.FilePath(caller), at) != Imports {
			t.Fatal("missing on-demand import")
		}
		for _, replacement := range []string{body, "", "\n" + body} {
			if replacement != body {
				if err := idx.Update(lib, []byte(replacement)); err != nil {
					t.Fatal(err)
				}
			}
			got := idx.PowerShellImplementation(caller, at)
			if replacement == "" {
				if len(got) != 0 {
					t.Fatalf("stale test binding %v", got)
				}
				continue
			}
			want := renamePosition(strings.Split(replacement, "Paint-Ink")[0])
			if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != want {
				t.Fatalf("cached=%v: expected %v, got %v", cached, want, got)
			}
			refs := idx.References(t.Context(), lib, want, false)
			if len(refs) != 2 || refs[0].Range.Start != at || refs[1].Range.Start.Line != 7 {
				t.Errorf("setup leaked outside tests or missed a child: %v", refs)
			}
		}
		before, after, _ := strings.Cut(code, "Paint-Ink")
		items := idx.Complete(caller, before+"paint-i"+after, renamePosition(before+"paint-i"))
		if len(items) != 1 || items[0].Label != "Paint-Ink" {
			t.Errorf("test completion ignored setup: %v", items)
		}
		if original != idx.DiskFile(caller) {
			t.Fatal("dependency edit reparsed the caller")
		}
	}
}

func TestPowerShellPesterIsolation(t *testing.T) {
	const caller = "file:///src/Brush.Tests.ps1"
	const setup = `BeforeAll { . ./brush.ps1 }; `
	const test = `Describe 'group' { It 'paints' { ▶Paint-Ink } }`
	const body = "function Paint-Ink { 1 }"
	idx := namespaceProject(t, map[string]string{
		"file:///src/brush.ps1": body,
		"file:///src/other.ps1": body,
	}, false)
	for _, code := range []string{
		`BeforeAll { . "$PSScriptRoot/$name.ps1" }; ` + test,
		`BeforeAll { . ./brush.ps1; . $plugin }; ` + test,
		`BeforeAll { . ./brush.ps1; . ./other.ps1 }; ` + test,
		`BeforeAll { . ./brush.ps1; function Paint-Ink { 2 } }; ` + test,
		`BeforeAll { if ($ok) { . ./brush.ps1 } }; ` + test,
		`. ./brush.ps1; BeforeAll { if ($ok) { . ./other.ps1 } }; ` + test,
		`$(BeforeAll { . ./brush.ps1 }); ` + test,
		`AfterAll { . ./brush.ps1 }; ` + test,
		`& { . ./brush.ps1 }; ` + test,
		`function BeforeAll { 1 }; ` + setup + test,
		`function It { 1 }; ` + setup + test,
		`if ($ok) { BeforeAll { . ./brush.ps1 } }; ` + test,
		`Describe 'first' { BeforeAll { . ./brush.ps1 } }; ` + test,
		setup + `Describe 'group' { ▶Paint-Ink }`,
		setup + `Describe 'group' { & { ▶Paint-Ink } }`,
		setup + `Other 'group' { It 'paints' { ▶Paint-Ink } }`,
		setup + `Describe 'group' { It 'paints' { '▶Paint-Ink' } }`,
	} {
		before, after, _ := strings.Cut(code, "▶")
		if err := idx.Update(caller, []byte(before+after)); err != nil || idx.Partial(caller) {
			t.Fatalf("parse %s: %v %v", code, err, idx.Problems(caller))
		}
		if got := idx.Definition(caller, renamePosition(before)); len(got) != 0 {
			t.Errorf("%s: unexpected setup import %v", code, got)
		}
	}
	const ordinary = "file:///src/Brush.ps1"
	before, after, _ := strings.Cut(setup+test, "▶")
	if err := idx.Update(ordinary, []byte(before+after)); err != nil {
		t.Fatal(err)
	}
	if got := idx.Definition(ordinary, renamePosition(before)); len(got) != 0 {
		t.Errorf("ordinary script block leaked a setup import %v", got)
	}
}
