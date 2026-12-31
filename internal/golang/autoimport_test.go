package golang

import (
	"os"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestUnsafeLocalImportsAreSkipped(t *testing.T) {
	const use = "package app\nfunc Run() { stamp.Tag() }"
	const source = "package stamp\nfunc Tag(){}"
	cases := map[string]map[string]string{
		"wrong package":           {"stamp/api.go": "package stamps\nfunc Tag(){}"},
		"test only":               {"stamp/api_test.go": source},
		"wrong build":             {"stamp/api.go": "//go:build absent_build_tag\n\n" + source},
		"outside internal parent": {"library/internal/stamp/api.go": source},
		"vendored":                {"vendor/stamp/api.go": source},
		"nested module":           {"lib/go.mod": "module other.dev/lib\n", "lib/stamp/api.go": source},
		"multiple providers":      {"lib/stamp/api.go": source, "stamp/api.go": source},
		"cycle":                   {"stamp/api.go": "package stamp\nimport _ \"app.dev/app\"\nfunc Tag(){}"},
		"missing selector":        {"stamp/api.go": source, "app/use.go": use + "\nvar _ = stamp.Missing"},
		"alias":                   {"stamp/api.go": source, "app/use.go": "package app\nimport x \"app.dev/stamp\"\nfunc Run(){x.Tag(); stamp.Tag()}"},
		"shadow":                  {"stamp/api.go": source, "app/use.go": "package app\nfunc Run(stamp int){ stamp.Tag() }"},
		"local and SDK":           {"fmt/api.go": "package fmt\nfunc Println(){}", "app/use.go": "package app\nfunc Run(){fmt.Println()}"},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			files["go.mod"] = "module app.dev\ngo 1.24"
			if _, ok := files["app/use.go"]; !ok {
				files["app/use.go"] = use
			}
			idx, uri := example(t, files)
			if edits := idx.Organize(uri("app/use.go")); len(edits) > 0 {
				t.Fatal(edits)
			}
		})
	}
}

func TestAutoImportsDeclineStaleCandidateAndIsolatedView(t *testing.T) {
	files := map[string]string{
		"go.mod":       "module app.dev\ngo 1.24",
		"app/use.go":   "package app\nfunc Run() { stamp.Tag() }",
		"stamp/api.go": "package stamp\nfunc Tag(){}",
	}
	idx, uri := example(t, files)
	use := uri("app/use.go")
	if len(idx.Organize(use)) != 1 {
		t.Fatal("missing local import")
	}
	stale := files["app/use.go"] + "\n"
	if items := idx.Complete(use, stale, mark(t, stale, "stamp.T|ag")); len(items) != 0 {
		t.Fatal("offered import completion against a different file version", items)
	}
	if err := os.WriteFile(protocol.FilePath(uri("stamp/api.go")), []byte("package stamp"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := idx.Organize(use); len(got) > 0 {
		t.Fatal("candidate changed on disk", got)
	}
	snapshot := NewSnapshot()
	snapshot.Config(protocol.FilePath(uri("go.mod")), []byte(files["go.mod"]))
	for _, path := range []string{"app/use.go", "stamp/api.go"} {
		snapshot.Update(uri(path), []byte(files[path]), true)
	}
	if got := snapshot.Organize(use); len(got) > 0 {
		t.Fatal("offered edits to a snapshot", got)
	}
	if items := snapshot.Complete(use, "", mark(t, files["app/use.go"], "stamp.T|ag")); len(items) > 0 {
		t.Fatal("offered missing package import in snapshot", items)
	}
}
