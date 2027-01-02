package server

import (
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Index a test workspace only as requested. Keeping the manifest separate
// from the buffers lets tests change a module without changing disk content.
type lexicalDemandTest struct {
	*loadQuery
	t     *testing.T
	root  string
	disk  map[string]string
	peeks map[string]bool
}

func newLexicalDemandTest(t *testing.T) *lexicalDemandTest {
	t.Helper()
	root := t.TempDir()
	q := &loadQuery{manifest: newManifest(onDemand), syntax: lexical.New(root), ctx: t.Context(), progress: func(string, int, int) {}}
	q.syntax.SetManifest(q.known)
	w := &lexicalDemandTest{q, t, root, make(map[string]string), make(map[string]bool)}
	q.peek = func(p string) ([]byte, error) {
		w.peeks[p] = true
		return []byte(w.disk[p]), nil
	}
	q.read = func(p string) { w.apply(p, w.disk[p]) }
	return w
}

func (w *lexicalDemandTest) path(name string) string {
	return filepath.Join(w.root, filepath.FromSlash(name))
}

func (w *lexicalDemandTest) add(p, body string) {
	w.disk[p] = body
	w.discover(p)
}

func (w *lexicalDemandTest) apply(p, body string) {
	w.t.Helper()
	if err := w.syntax.Update(fileURI(p), []byte(body)); err != nil {
		w.t.Fatal(err)
	}
	w.mark(p, protocol.Parsed)
}

func TestPowerShellBuildDemand(t *testing.T) {
	const module = `$scripts = @(
    "$PSScriptRoot/src/use.ps1"
    "$PSScriptRoot/src/lib/*"
)
$files = Get-ChildItem $scripts -File | Select-Object -Unique
$sb = [System.Text.StringBuilder]""
foreach ($f in $files) {
    $null = $sb.AppendLine(". '$($f.FullName)'")
}
$sb.ToString() | Set-Content "$PSScriptRoot/bin/Tools.psm1"
`
	for _, method := range []string{"definition", "declaration", "implementation", "references"} {
		t.Run(method, func(t *testing.T) {
			q := newLexicalDemandTest(t)
			build, caller, provider := q.path("build.ps1"), q.path("src/use.ps1"), q.path("src/lib/ink.ps1")
			const impl = "function Get-Ink { 'blue' }"
			q.add(build, module)
			q.add(caller, "function Other { . ./init.ps1; Setup }\nfunction Show { Get-Ink }")
			q.add(q.path("src/init.ps1"), "function Setup { 'ready' }")
			q.add(provider, impl)
			noise := q.path("tools/another.ps1")
			q.add(noise, impl)
			at := protocol.Position{Line: 1, Character: 16}
			decl := protocol.Position{Character: 9}
			if method == "references" {
				q.prepareSnapshot("textDocument/references", provider, decl)
				if refs := q.syntax.References(t.Context(), fileURI(provider), decl, false); len(refs) != 1 || refs[0].URI != fileURI(caller) || refs[0].Range.Start != at {
					t.Fatalf("references %+v", refs)
				}
				return
			}
			// Following a dot source first must not mark the whole file ready.
			q.dependencies(caller, protocol.Position{Character: 31})
			q.prepareSnapshot("textDocument/"+method, caller, at)
			if got := q.syntax.Definition(fileURI(caller), at); len(got) != 1 || got[0].URI != fileURI(provider) || got[0].Range.Start != decl {
				t.Fatalf("target %+v", got)
			}
			if !q.pending(noise) {
				t.Fatal("loaded a file outside the module")
			}
			q.apply(build, "# disabled")
			q.dependencies(caller, at)
			if got := q.syntax.Definition(fileURI(caller), at); len(got) != 0 {
				t.Fatalf("stale %+v", got)
			}
			q.apply(build, module)
			q.add(q.path("src/lib/alternative.ps1"), impl)
			q.dependencies(caller, at)
			if got := q.syntax.Definition(fileURI(caller), at); len(got) != 0 {
				t.Fatalf("ambiguous %+v", got)
			}
		})
	}
}
