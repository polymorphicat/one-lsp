package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const psRecipe = `$scripts = @(
    "$PSScriptRoot/src/main.ps1"
    "$PSScriptRoot/src/helpers/*"
)
$files = Get-ChildItem $scripts -File | Select-Object -Unique
$sb = [System.Text.StringBuilder]""
foreach ($f in $files) {
    $null = $sb.AppendLine(". '$($f.FullName)'")
}
$sb.ToString() | Set-Content "$PSScriptRoot/bin/Tools.psm1" -Encoding UTF8
`

func TestPowerShellModuleInputs(t *testing.T) {
	const build, caller, helper = "file:///src/build.ps1", "file:///src/src/main.ps1", "file:///src/src/helpers/ink.ps1"
	const body = "function Format-Ink { 'red' }\n"
	const prefix = "function Show-Ink { "
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{
			build: psRecipe, caller: prefix + "FoRmAt-INK }", helper: body,
			"file:///src/src/unlisted.ps1":           body,
			"file:///src/src/helpers/nested/ink.ps1": body,
			"file:///src/src/helpers/ink.psm1":       body,
			"file:///other/src/helpers/ink.ps1":      body,
		}, cached)
		at := renamePosition(prefix)
		defs := idx.PowerShellImplementation(caller, at)
		if len(defs) != 1 || defs[0].URI != helper || defs[0].Range.Start.Character != 9 {
			t.Fatalf("cached=%v implementation %+v", cached, defs)
		}
		if refs := idx.References(t.Context(), helper, defs[0].Range.Start, false); len(refs) != 1 || refs[0].URI != caller || refs[0].Range.Start != at {
			t.Fatalf("cached=%v references %+v", cached, refs)
		}
		check := func(uri, text string, want string) {
			t.Helper()
			if err := idx.Update(uri, []byte(text)); err != nil {
				t.Fatal(err)
			}
			got := idx.Definition(caller, at)
			if want == "" && len(got) != 0 || want != "" && (len(got) != 1 || got[0].URI != want) {
				t.Fatalf("cached=%v after %s, wanted %q, got %+v", cached, uri, want, got)
			}
		}
		check(build, strings.Replace(psRecipe, "helpers/*", "not-included/*", 1), "")
		check(build, psRecipe, helper)
		alt := "file:///src/src/helpers/other.ps1"
		check(alt, body, "")
		check(alt, "function Another { 'other' }", helper)
		check(caller, prefix+"Format-Ink }\n"+body, "")
		check(caller, prefix+"$FormatInk }", "")
		check(caller, prefix+"Format-Ink }", helper)
		idx.Remove(build)
		if got := idx.Definition(caller, at); len(got) != 0 {
			t.Fatalf("stale result %+v", got)
		}
	}
}

func TestPowerShellBuildIsStatic(t *testing.T) {
	dynamic := []struct{ from, to string }{
		{"src/helpers/*", "src/$folder/*"},
		{"src/helpers/*", "../src/helpers/*"},
		{"src/helpers/*", "src/hel*/ink.ps1"},
		{"src/helpers/*", "src//ink.ps1"},
		{"src/helpers/*", "src/./ink.ps1"},
		{"$files =", "$scripts += $unknown\n$files ="},
		{"$sb =", "$files = Get-Other\n$sb ="},
		{"Get-ChildItem $scripts", "Get-ChildItem $other"},
		{"in $files", "in $other"},
		{"$($f.FullName)", "$($other.FullName)"},
		{"$sb.AppendLine", "$other.AppendLine"},
		{"$sb.ToString()", "$sb = $other\n$sb.ToString()"},
		{"$sb.ToString()", "$other.ToString()"},
		{"$null = ", "# $null = "},
		{`$null = $sb.AppendLine(". '$($f.FullName)'")`, `foreach ($f in $others) { $null = $sb.AppendLine(". '$($f.FullName)'") }`},
		{"Tools.psm1", "Tools.txt"},
	}
	const uri = "file:///src/build.ps1"
	idx := New("/src")
	for _, tc := range dynamic {
		src := strings.Replace(psRecipe, tc.from, tc.to, 1)
		if src == psRecipe {
			t.Fatal("bad mutation", tc)
		}
		if err := idx.Update(uri, []byte(src)); err != nil {
			t.Fatal(err)
		}
		if files := idx.files[protocol.FilePath(uri)].spaces; len(files) != 0 {
			t.Errorf("%v produced %v", tc, files)
		}
	}
}
