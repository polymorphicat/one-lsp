package tsbridge

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/compiler"
)

const scheduledConfig = "/app/tsconfig.json"
const scheduledModel = "/app/model.ts"

// The model is excluded as a root and must still be resolved and charged.
// Keep an excluded caller alongside the eligible ones.
func scheduledReferenceInputs() map[string]string {
	const use = "import {Store} from '../model'; new Store().visit()"
	texts := map[string]string{
		scheduledConfig:      `{"include":["src/*.ts"],"exclude":["src/hidden.ts"],"compilerOptions":{"noLib":true}}`,
		scheduledModel:       "export class Store { visit() {} }",
		"/app/src/hidden.ts": use,
	}
	for i := range 48 {
		texts[fmt.Sprintf("/app/src/use%02d.ts", i)] = use + strings.Repeat("\n", i)
	}
	return texts
}

func TestReferenceProjectScheduledRoots(t *testing.T) {
	texts := scheduledReferenceInputs()
	files := NewFileSet(maps.Clone(texts))
	opts, host := referenceOptions(scheduledConfig, files, files, maxReferenceNodes)
	if host == nil || len(opts.Config.FileNames()) != 48 {
		t.Fatal("missing configured roots")
	}
	// Use the normal ordered host as the source of truth for include order
	// and source accounting. No speculative files are attached to it.
	ordinary := &ReferenceProject{program: compiler.NewProgram(opts), host: host, config: scheduledConfig, scope: files, files: files}
	count := host.nodes.Load()
	candidate := newReferenceProject(t.Context(), scheduledConfig, nil, maps.Clone(texts), count)
	if !candidate.Usable() || candidate.host.nodes.Load() != count {
		t.Fatal("exact budget rejected or charged differently")
	}
	if _, retained := candidate.host.CompilerHost.(*referenceRootHost); retained {
		t.Fatal("retained construction state")
	}
	order := func(p *ReferenceProject) []string {
		var paths []string
		for _, f := range p.program.SourceFiles() {
			paths = append(paths, f.FileName())
		}
		return paths
	}
	if !slices.Equal(order(ordinary), order(candidate)) || !candidate.HasSource(scheduledModel) || candidate.HasSource("/app/src/hidden.ts") {
		t.Fatal("resolution or inclusion changed")
	}
	off := strings.Index(texts[scheduledModel], "visit")
	query := MemberQuery{Method: "textDocument/references", At: Position{Character: uint32(off)}, Offset: off}
	answers := func(p *ReferenceProject) map[Site]int {
		result, ok := p.Navigation(t.Context(), scheduledModel, query)
		if !ok || result.ReferenceTarget.Path != scheduledModel || len(result.Sites) != 48 {
			t.Fatalf("unexpected target or count: %v, %d", result.ReferenceTarget, len(result.Sites))
		}
		got := map[Site]int{}
		for _, site := range result.Sites {
			got[site]++
		}
		return got
	}
	if !maps.Equal(answers(ordinary), answers(candidate)) {
		t.Fatal("reference locations changed")
	}
	for _, limit := range []int64{1, count - 1} {
		if newReferenceProject(t.Context(), scheduledConfig, nil, maps.Clone(texts), limit) != nil {
			t.Fatalf("accepted node limit %d", limit)
		}
	}
	name := "/app/src/use00.ts"
	if !candidate.Update(t.Context(), name, texts[name]+"\n") || !candidate.HasSource(scheduledModel) {
		t.Fatal("failed to reuse the completed program")
	}
}

type interruptReferenceHost struct {
	compiler.CompilerHost
	interrupt func()
}

func (h *interruptReferenceHost) GetSourceFile(o ast.SourceFileParseOptions) *ast.SourceFile {
	if o.FileName == scheduledModel {
		h.interrupt()
	}
	return h.CompilerHost.GetSourceFile(o)
}

func TestReferenceProjectScheduledInterruption(t *testing.T) {
	for _, mode := range []string{"cancel", "panic"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			texts := scheduledReferenceInputs()
			files := NewFileSet(texts)
			opts, host := referenceOptions(scheduledConfig, files, files, maxReferenceNodes)
			if host == nil {
				t.Fatal("no reference host")
			}
			interrupted := false
			probe := &interruptReferenceHost{CompilerHost: host.CompilerHost, interrupt: func() {
				interrupted = true
				if mode == "panic" {
					panic("simulated host error")
				}
				cancel()
			}}
			host.CompilerHost = probe
			prog := buildReferenceProgram(ctx, opts, host, texts)
			if !interrupted || prog != nil || host.CompilerHost != probe {
				t.Fatal("unhandled interruption or retained preparation host")
			}
		})
	}
}
