package golang

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestImportEditsAreConservative(t *testing.T) {
	const header = "// license\npackage demo\n\n/*\n#include <stdlib.h>\n*/\nimport \"C\"\n"
	const src = header + "import (\n\t_ \"embed\"\n\talias \"strings\" // keep\n)\nfunc F(){fmt.Println(alias.ToUpper(\"x\"))}\n"
	e, ok := importEdit(src, []string{"fmt"}, map[string]bool{"C": true, "embed": true, "strings": true})
	if !ok {
		t.Fatal("no edit")
	}
	a, _ := protocol.Offset(src, e.Range.Start)
	b, _ := protocol.Offset(src, e.Range.End)
	out := src[:a] + e.NewText + src[b:]
	if !strings.HasPrefix(out, header) || !strings.Contains(out, `alias "strings" // keep`) || !strings.Contains(out, `_ "embed"`) || !strings.Contains(out, `import "fmt"`) {
		t.Fatal(out)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "", out, parser.AllErrors|parser.ParseComments); err != nil {
		t.Fatal(err)
	}
	if _, ok := importEdit(out, nil, nil); ok {
		t.Fatal("not idempotent")
	}
	idx, uri := example(t, map[string]string{"go.mod": "module test\ngo 1.24", "a.go": "package test\nfunc F(){rand.Read(nil)}"})
	if edits := idx.Organize(uri("a.go")); len(edits) > 0 {
		t.Fatal("ambiguous crypto/rand and math/rand", edits)
	}
}
func TestConfigAndDiagnosticBoundaries(t *testing.T) {
	env := filepath.Join(t.TempDir(), "go.env")
	root := filepath.Join(t.TempDir(), "go")
	if err := os.WriteFile(env, []byte("GOPATH="+root+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOENV", env)
	t.Setenv("GOPATH", "")
	t.Setenv("GOMODCACHE", "")
	if idx := New(); idx.cache != filepath.Join(root, "pkg/mod") {
		t.Fatal(idx.cache)
	}
	isolated := NewSnapshot()
	if isolated.cache != "" || isolated.build.GOROOT != "" {
		t.Fatal("snapshot read SDK")
	}
	idx, uri := example(t, map[string]string{"main.go": "package p\nvar X = 0"})
	u := uri("main.go")
	if state, _ := idx.Diagnostics(u); state.State != "incomplete" {
		t.Fatal(state)
	}
	for _, src := range []string{"", "//line elsewhere.go:155\npackage p\nvar X int = \"bad\"", "package p\nfunc fail(", "package p\n" + strings.Repeat("var _ = missing\n", 250)} {
		idx.Update(u, []byte(src), true)
		_, items := idx.Diagnostics(u)
		if len(items) == 0 || len(items) > maxProblems {
			t.Fatalf("%d errors for %d bytes", len(items), len(src))
		}
		for _, d := range items {
			_, a := protocol.Offset(src, d.Range.Start)
			_, b := protocol.Offset(src, d.Range.End)
			if !a || !b {
				t.Fatalf("out of bounds %+v for %q", d.Range, src)
			}
		}
	}
	idx.Update(u, []byte("package p"), true)
	if _, items := idx.Diagnostics(u); len(items) != 0 {
		t.Fatal(items)
	}
}

func TestMissingWorkspaceMemberCannotSelectDependencyVersion(t *testing.T) {
	const src = "package p\nimport \"example.org/lib\"\nvar _ = lib.Value()"
	idx, uri := example(t, map[string]string{
		"go.work":    "go 1.24\nuse (\n ./app\n ./other\n)\nreplace example.org/lib v1.0.0 => ./lib",
		"app/go.mod": "module example.org/app\ngo 1.24\nrequire example.org/lib v1.0.0",
		"app/a.go":   src, "lib/go.mod": "module example.org/lib\ngo 1.24", "lib/lib.go": "package lib\nfunc Value() int {return 1}",
	})
	u := uri("app/a.go")
	at := mark(t, src, "lib.|Value")
	if check, _ := idx.Diagnostics(u); check.Reason != "missingWorkspaceMember" || len(idx.Definition(u, at)) != 0 {
		t.Fatal(check)
	}
	idx.Config(protocol.FilePath(uri("other/go.mod")), []byte("module example.org/other\ngo 1.24"))
	if check, items := idx.Diagnostics(u); check.State != "checked" || len(items) != 0 || len(idx.Definition(u, at)) != 1 {
		t.Fatal(check, items)
	}
}

func TestImportBoundaries(t *testing.T) {
	const ledger = "example.org/shop/billing/internal/ledger"
	const source = "package client\nimport api \"" + ledger + "\"\nvar _ = api.Total\n"
	idx, uri := example(t, map[string]string{
		"go.work":                             "go 1.24\nuse (\n ./shop\n ./reports\n)\n",
		"shop/go.mod":                         "module example.org/shop\ngo 1.24\n",
		"reports/go.mod":                      "module example.org/shop/billing/reports\ngo 1.24\n",
		"shop/billing/internal/ledger/sum.go": "package ledger\nconst Total = 1",
		"shop/billing/internal/ledger/internal/data.go": "package data\nconst Total = 2",
		"shop/billing/internalized/sum.go":              "package public\nconst Total = 3",
		"shop/billing/client.go":                        source,
		"shop/billing/client_test.go":                   strings.Replace(source, "package client", "package client_test", 1),
		"reports/client.go":                             source,
		"shop/billing2/client.go":                       source,
		"shop/billing/tools/client.go":                  strings.Replace(source, ledger, ledger+"/internal", 1),
		"shop/sdk/src/internal/foo/foo.go":              "package foo\nconst Total = 4",
		"shop/sdk/src/tools/client.go":                  strings.Replace(source, ledger, "internal/foo", 1),
		"shop/host/client.go":                           strings.Replace(source, ledger, "internal/foo", 1),
		"shop/tools/client.go":                          strings.Replace(source, ledger, "example.org/shop/billing/internalized", 1),
	})
	idx.build.GOROOT = protocol.FilePath(uri("shop/sdk"))
	for _, tc := range []struct {
		file   string
		denied bool
	}{
		{"shop/billing/client.go", false},
		{"shop/billing/client_test.go", false},
		{"reports/client.go", false},
		{"shop/billing2/client.go", true},
		{"shop/billing/tools/client.go", true},
		{"shop/tools/client.go", false},
		{"shop/sdk/src/tools/client.go", false},
		{"shop/host/client.go", true},
	} {
		t.Run(tc.file, func(t *testing.T) {
			report, problems := idx.Diagnostics(uri(tc.file))
			if tc.denied {
				if len(problems) != 1 || problems[0].Code != "go.import" || !strings.Contains(problems[0].Message, "use of internal package") || problems[0].Range.Start != mark(t, source, `import api |"`) {
					t.Errorf("expected a diagnostic on the forbidden import: %+v %+v", report, problems)
				}
			} else if report.State != "checked" || len(problems) != 0 {
				t.Errorf("valid import rejected: %+v %+v", report, problems)
			}
		})
	}
}

func TestImportProgramFollowsUnsavedPackageChanges(t *testing.T) {
	const library = "package job\nfunc Run() {}\n"
	const command = "package main\nfunc Run() {}\nfunc main() { Run() }\n"
	const client = "package client\nimport job \"example.org/job\"\nfunc Run(){job.Run()}\n"
	idx, uri := example(t, map[string]string{
		"go.mod":           "module example.org\ngo 1.24",
		"job/job.go":       library,
		"job/job_test.go":  strings.Replace(client, "package client", "package main_test", 1),
		"client/client.go": client,
	})
	check := func(name string, denied bool) {
		t.Helper()
		report, problems := idx.Diagnostics(uri(name))
		if denied {
			if len(problems) != 1 || problems[0].Code != "go.import" || !strings.Contains(problems[0].Message, "is a program") {
				t.Errorf("expected import of a command to fail: %+v %+v", report, problems)
			}
		} else if report.State != "checked" || len(problems) != 0 {
			t.Errorf("valid import rejected: %+v %+v", report, problems)
		}
	}
	check("client/client.go", false)
	idx.Update(uri("job/job.go"), []byte(command), true)
	check("client/client.go", true)
	check("job/job_test.go", false)
	idx.Update(uri("job/job.go"), []byte(library), false)
	check("client/client.go", false)
}
