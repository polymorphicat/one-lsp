package golang

import (
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"golang.org/x/mod/module"
)

func TestWorkspaceRequirementsFollowManifest(t *testing.T) {
	const work = "go 1.24\nuse (\n ./consumer\n ./library\n)\n"
	const lib = "module example.net/library\nrequire dep.net/root v1.9.0\n"
	idx, uri := example(t, map[string]string{
		"go.work":         work,
		"consumer/go.mod": "module example.net/consumer\nrequire dep.net/root v1.4.0\nrequire dep.net/root/extra v1.1.0\n",
		"library/go.mod":  lib,
	})
	dir := filepath.Dir(protocol.FilePath(uri("consumer/go.mod")))
	require := func(path, want, version string) {
		t.Helper()
		plan := idx.modulePlan(dir)
		if plan == nil || plan.missing || plan.requirement(path) != (module.Version{Path: want, Version: version}) {
			t.Fatalf("wrong selection for %q in %+v", path, plan)
		}
	}
	require("dep.net/root/a", "dep.net/root", "v1.9.0")
	require("dep.net/root/extra/sub", "dep.net/root/extra", "v1.1.0")
	require("dep.net/rootish", "", "")
	before := idx.modulePlan(dir)
	if idx.plans.bytes == 0 {
		t.Fatal("missing memory count")
	}
	moduleFile := protocol.FilePath(uri("library/go.mod"))
	idx.Config(moduleFile, []byte("module example.net/library\nrequire dep.net/root v1.10.0\n"))
	if idx.modulePlan(dir) == before {
		t.Fatal("stale configuration")
	}
	require("dep.net/root", "dep.net/root", "v1.10.0")
	idx.Config(moduleFile, nil)
	if !idx.modulePlan(dir).missing {
		t.Fatal("missing member assumed present")
	}
	idx.Config(moduleFile, []byte(lib))
	require("dep.net/root", "dep.net/root", "v1.9.0")
	idx.Config(protocol.FilePath(uri("go.work")), nil)
	if idx.modulePlan(dir) != nil || idx.plans.bytes != 0 {
		t.Fatal("removed workspace retained")
	}
}

func TestReverseImportsTrackChangingEdges(t *testing.T) {
	const decl = "package library\ntype Row struct { Value int }"
	const use = "package caller\nimport l \"app.dev/library\"\nvar _ = l.Row{}.Value"
	idx, uri := example(t, map[string]string{
		"go.mod":         "module app.dev\n",
		"library/lib.go": decl,
		"use.go":         use,
		"pass/pass.go":   "package pass\nimport l \"app.dev/library\"\ntype Other = l.Row",
		"via/use.go":     "package via\nimport \"app.dev/pass\"\nvar _ = pass.Other{}.Value",
	})
	check := func(n int) {
		t.Helper()
		hits := idx.References(uri("library/lib.go"), mark(t, decl, "{ |Value"), false)
		if len(hits) != n || idx.reverse.bytes == 0 {
			t.Fatalf("got %v want %d", hits, n)
		}
	}
	check(2)
	check(2)
	idx.Update(uri("use.go"), []byte("package caller\nvar Value = 1"), true)
	if idx.reverse.users != nil || idx.reverse.bytes != 0 {
		t.Fatal("stale import edges")
	}
	check(1)
	idx.Update(uri("use.go"), []byte(use), true)
	check(2)
	idx.Remove(uri("via/use.go"))
	check(1)
	idx.Config(protocol.FilePath(uri("go.mod")), []byte("module elsewhere.dev\n"))
	if idx.reverse.users != nil {
		t.Fatal("stale module edges")
	}
}
