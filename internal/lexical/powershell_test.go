package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Query at ▶. A ◀ marks the exact declaration, including a variable sigil.
func TestPowerShellScope(t *testing.T) {
	const uri = "file:///src/run.ps1"
	strip := strings.NewReplacer("▶", "", "◀", "").Replace
	for _, code := range []string{
		`function ◀Get-Ink { 'red' }; get-▶ink`,
		`function ◀Get-Ink { 'red' }; & ▶GET-INK`,
		`▶Get-Ink; function Get-Ink { 'red' }`,
		`function ◀Tone { 'red' }; $Tone = 1; ▶tone`,
		`function Tone { 'red' }; ◀$Tone = 1; ▶$tone`,
		`◀$Name = 'outer'; function Test-Name { $name = ▶$Name }`,
		`$Name = 'outer'; function Test-Name { ◀$name = $Name; ▶$NAME }`,
		`$Name = 'outer'; function Test-Name([string]◀$Name) { "📘 ▶$name" }`,
		`function Test-Name { param([string]◀$Name); "▶${name}" }`,
		`param([string]◀$Title); Write-Host ▶$title`,
		`function Run(◀$n) { if ($n) { ▶$N = 2 } }`,
		`function Run { [int]◀$n = 1; $N += 2; ▶$n }`,
		`function Run { ◀$n = 1; ▶$N = 2 }`,
		`function Run { ◀$n = 1; ▶$local:N }`,
		`◀$Name = 'a'; function Test-Name($Name) { ▶$script:name }`,
		`$Name = 'a'; function Test-Name { ▶$local:Name }`,
		`$Name = 'a'; ▶$env:Name`,
		`$Name = 'a'; '▶$Name'`,
		`$Name = 'a'; # ▶$Name`,
		`◀$Name = 'a'; & { param($Name) $Name }; ▶$Name`,
		`$Name = 'a'; & { param(◀$Name) ▶$Name }`,
		`function Run { function ◀Local-Task { 1 }; ▶Local-Task }`,
		`function Run { function Local-Task { 1 } }; ▶Local-Task`,
		`foreach (◀$item in $Items) { Write-Host ▶$item }`,
		`$obj.Title = 1; ▶$obj`,
		`$items[0] = 1; ▶$items`,
		`function Tone { 1 }; $obj.▶Tone()`,
		`function Tone { 1 }; & ▶$Tone`,
		`function Tone { 1 }; Write-Host ▶Tone`,
		`function Tone { 1 }; Write-Host '▶Tone'`,
		`if ($enabled) { function Tone { 1 } }; ▶Tone`,
	} {
		idx := New("/src")
		if err := idx.Update(uri, []byte(strip(code))); err != nil || idx.Partial(uri) {
			t.Errorf("parse %q: %v %v", code, err, idx.Problems(uri))
			continue
		}
		before, _, _ := strings.Cut(code, "▶")
		got := idx.Definition(uri, renamePosition(strip(before)))
		decl, _, present := strings.Cut(code, "◀")
		if !present {
			if len(got) != 0 {
				t.Errorf("%s: unexpected binding %+v", code, got)
			}
		} else if want := renamePosition(strip(decl)); len(got) != 1 || got[0].URI != uri || got[0].Range.Start != want {
			t.Errorf("%s: expected %+v, got %+v", code, want, got)
		}
	}
}

func TestPowerShellDotSource(t *testing.T) {
	const uri = "file:///src/run.ps1"
	const lib = "file:///src/lib/ink.ps1"
	const body = "function Format-Ink { 'red' }\n$Color = 'red'\n"
	idx := namespaceProject(t, map[string]string{
		lib:                          body,
		"file:///src/lib/second.ps1": body,
		"file:///src/bridge.ps1":     `. "$PSScriptRoot/lib/ink.ps1"`,
		"file:///src/setup.ps1":      `function Setup { . ./lib/ink.ps1 }`,
		"file:///other/ink.ps1":      body,
	}, false)
	for _, tc := range []struct {
		code string
		want bool
	}{
		{`. ./lib/ink.ps1; ▶Format-Ink`, true},
		{`. .\lib\ink.ps1; ▶Format-Ink`, true},
		{`. './lib/ink.ps1'; ▶Format-Ink`, true},
		{`. "$psSCRIPTroot/lib/ink.ps1"; ▶FORMAT-INK`, true},
		{`. "${PSScriptRoot}\lib\ink.ps1"; ▶format-ink`, true},
		{`. $PSScriptRoot\lib\ink.ps1; ▶Format-Ink`, true},
		{`. ./bridge.ps1; ▶Format-Ink`, true},
		{`. ./lib/ink.ps1; Write-Host ▶$color`, true},
		{`function Load { . ./lib/ink.ps1; ▶Format-Ink }`, true},
		{`▶Format-Ink; . ./lib/ink.ps1`, false},
		{`function Load { . ./lib/ink.ps1 }; ▶Format-Ink`, false},
		{`. ./setup.ps1; ▶Format-Ink`, false},
		{`if ($ok) { . ./lib/ink.ps1 }; ▶Format-Ink`, false},
		{`& ./lib/ink.ps1; ▶Format-Ink`, false},
		{`Import-Module ./lib/ink.ps1; ▶Format-Ink`, false},
		{`. $path; ▶Format-Ink`, false},
		{`. '$PSScriptRoot/lib/ink.ps1'; ▶Format-Ink`, false},
		{`. "$PSScriptRoot/lib/$name.ps1"; ▶Format-Ink`, false},
		{`. "$(Get-Location)/lib/ink.ps1"; ▶Format-Ink`, false},
		{`. './lib/*.ps1'; ▶Format-Ink`, false},
		{`. '/src/lib/ink.ps1'; ▶Format-Ink`, false},
		{`. ../other/ink.ps1; ▶Format-Ink`, false},
		{`. ./lib/ink.ps1; . ./lib/second.ps1; ▶Format-Ink`, false},
		{`. ./lib/ink.ps1; . $plugin; ▶Format-Ink`, false},
		{`. ./lib/ink.ps1; . ./missing.ps1; ▶Format-Ink`, false},
		{`. ./lib/ink.ps1; ▶Format-Ink; . ./lib/second.ps1`, true},
	} {
		before, after, _ := strings.Cut(tc.code, "▶")
		if err := idx.Update(uri, []byte(before+after)); err != nil || idx.Partial(uri) {
			t.Errorf("parse %q: %v %v", tc.code, err, idx.Problems(uri))
			continue
		}
		got := idx.Definition(uri, renamePosition(before))
		if tc.want && (len(got) != 1 || got[0].URI != lib) || !tc.want && len(got) != 0 {
			t.Errorf("%s: expected imported=%v, got %+v", tc.code, tc.want, got)
		}
	}
}

func TestPowerShellReferencesAndCache(t *testing.T) {
	const caller = "file:///src/run.ps1"
	const lib = "file:///src/ink.ps1"
	const body = "function Get-Ink { 'red' }\n"
	const code = `. "$PSScriptRoot/ink.ps1"
Get-Ink
function Show-Ink($Shade) {
    get-ink $shade
    "🌿 $Shade"
}
function Get-Ink { 'local' }
Get-Ink
`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{
			caller: code, lib: body,
			"file:///src/noise.ps1": body + "Get-Ink\n",
			"file:///other/ink.ps1": body,
		}, cached)
		call := protocol.Position{Line: 1}
		defs := idx.PowerShellImplementation(caller, call)
		if len(defs) != 1 || defs[0].URI != lib || defs[0].Range.Start.Character != 9 {
			t.Fatalf("implementation %+v", defs)
		}
		if got := idx.Definition(caller, protocol.Position{Character: 5}); len(got) != 1 || got[0].URI != lib || got[0].Range != (protocol.Range{}) {
			t.Fatalf("source navigation %+v", got)
		}
		if got := idx.Definition(caller, protocol.Position{Line: 7}); len(got) != 1 || got[0].URI != caller || got[0].Range.Start.Line != 6 {
			t.Fatalf("shadowed command %+v", got)
		}
		refs := idx.References(t.Context(), lib, defs[0].Range.Start, false)
		if len(refs) != 2 || refs[0].URI != caller || refs[0].Range.Start != call || refs[1].URI != caller || refs[1].Range.Start.Line != 3 {
			t.Fatalf("unrelated, shadowed or missing command references %+v", refs)
		}
		at := protocol.Position{Line: 3, Character: 13}
		refs = idx.References(t.Context(), caller, at, false)
		if len(refs) != 2 || refs[0].Range.Start.Line != 3 || refs[1].Range.Start != (protocol.Position{Line: 4, Character: 8}) {
			t.Fatalf("parameter references %+v", refs)
		}
		if got := idx.PowerShellImplementation(caller, at); len(got) > 0 {
			t.Fatalf("variable implementation %+v", got)
		}
		before := idx.DiskFile(caller)
		idx.Remove(lib)
		if got := idx.Definition(caller, call); len(got) != 0 {
			t.Fatalf("stale target %+v", got)
		}
		if err := idx.Update(lib, []byte("\n"+body)); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(caller, call); len(got) != 1 || got[0].Range.Start.Line != 1 || before != idx.DiskFile(caller) {
			t.Fatalf("updated target %+v", got)
		}
	}
}

func TestPowerShellCompletion(t *testing.T) {
	const uri = "file:///src/run.ps1"
	idx := namespaceProject(t, map[string]string{
		uri:                   "Get-Date",
		"file:///src/ink.ps1": "function Format-Ink { 'red' }\n$Shade = 1",
	}, false)
	before := idx.DiskFile(uri)
	for _, tc := range []struct{ code, want string }{
		{`. ./ink.ps1; format-i▶`, "Format-Ink"},
		{`. ./ink.ps1; Write-Host $sh▶`, "Shade"},
		{`function Run($Shade) { Write-Host $sh▶ }`, "Shade"},
		{`function Run($Shade) { sh▶ }`, ""},
		{`format-i▶; . ./ink.ps1`, ""},
		{`. ./ink.ps1; 'format-i▶'`, ""},
		{`. ./ink.ps1; # format-i▶`, ""},
	} {
		prefix, suffix, _ := strings.Cut(tc.code, "▶")
		var labels []string
		for _, item := range idx.Complete(uri, prefix+suffix, renamePosition(prefix)) {
			labels = append(labels, item.Label)
			if item.TextEdit == nil || item.TextEdit.NewText != item.Label {
				t.Errorf("%s: missing token edit %+v", tc.code, item)
			}
		}
		if !slices.Equal(labels, strings.Fields(tc.want)) || before != idx.DiskFile(uri) {
			t.Errorf("%s: got %q, want %q without changing the indexed file", tc.code, labels, tc.want)
		}
	}
}

func TestPowerShellEmptyScripts(t *testing.T) {
	const uri = "file:///src/library.ps1"
	idx := namespaceProject(t, map[string]string{uri: "function Get-Color { 'red' }\n"}, true)
	for _, src := range []string{"", " \t\r\n", "\uFEFF\t# hi", "<# complete #>", "# 🎨\r\n<# block\n #> # comment\n"} {
		if err := idx.Update(uri, []byte(src)); err != nil || idx.Partial(uri) || len(idx.Problems(uri)) != 0 {
			t.Errorf("valid empty script %q: %v, %v", src, err, idx.Problems(uri))
		}
	}
	for _, src := range []string{"(", "<#", "<# incomplete", "# ok\r\n(", "<# complete #> ("} {
		if err := idx.Update(uri, []byte(src)); err != nil || !idx.Partial(uri) {
			t.Errorf("malformed script %q: %v, partial %v", src, err, idx.Partial(uri))
		}
	}
}
