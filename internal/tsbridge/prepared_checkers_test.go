package tsbridge

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// The ordinary editor serializes user-visible requests. Stress a stronger
// condition by giving different programs the very same active source node.
// The compiler's per-program checkers deliberately see different symbols for
// that node because the imported file has different bytes in the two views.
func TestPreparedDefinitionsOverlapCheckers(t *testing.T) {
	for _, ext := range []string{".ts", ".tsx"} {
		t.Run(ext, func(t *testing.T) {
			const config = "/shared/tsconfig.json"
			const leaf = "/shared/choice.ts"
			const decl = "export class Choice<T> { visit(value:T): T {return value} }"
			caller := "/shared/use" + ext
			call := "import { Choice } from './choice'; const box = new Choice<number>(); box.visit(1);"
			if ext == ".tsx" {
				call += " const heading = <h1>Header</h1>;"
			}
			input := map[string]string{
				config: `{"compilerOptions":{"noLib":true, "strict":true,"jsx":"preserve"}}`,
				leaf:   decl, caller: call,
				"/shared/other.ts": "import { Choice } from './choice'; new Choice<number>().visit(2)",
			}
			ctx := t.Context()
			scope := NewFileSet(maps.Clone(input))
			full := NewReferenceProject(ctx, config, scope, maps.Clone(input))
			if !full.Usable() {
				t.Fatal("full program failed")
			}
			file := full.program.GetSourceFile(caller)
			if file == nil || !file.IsBound() {
				t.Fatal("unbound active file")
			}

			// Isolate checker concurrency from the actual publication window,
			// which is exercised independently by TestPreparedDefinitionsOverlap.
			root := &referenceRoot{options: file.ParseOptions(), text: call}
			root.file.Store(file)
			scope.pending.Store(&preparedSources{roots: map[string]*referenceRoot{caller: root}})
			alternate := "/* local version */ " + decl
			read := func(name string) (string, bool) {
				if name == leaf {
					return alternate, true
				}
				s, ok := input[name]
				return s, ok
			}
			opts, _ := programOptions([]string{caller}, config, false, scope, read, false)
			opts.Host = preparedHost{opts.Host, scope}
			small := compiler.NewProgram(opts)
			scope.pending.Store(nil)
			if small.GetSourceFile(caller) != file || small.GetSourceFile(leaf) == full.program.GetSourceFile(leaf) ||
				small.GetSourceFile("/shared/other.ts") != nil {
				t.Fatal("expected the same active tree and independent import graphs")
			}

			// These are the actual single-threaded compiler pools used by the
			// adapter. Each program has exactly one reader at a time.
			a, releaseA := full.program.GetTypeCheckerForFile(ctx, file)
			defer releaseA()
			b, releaseB := small.GetTypeCheckerForFile(ctx, file)
			defer releaseB()
			if a == b {
				t.Fatal("shared checker")
			}
			offset := strings.Index(call, "visit")
			q := MemberQuery{Method: "textDocument/definition", Offset: offset, At: Position{Character: uint32(offset)}}
			n := astnav.GetTouchingPropertyName(file, offset)
			start := make(chan struct{})
			ready, done := make(chan struct{}, 2), make(chan error, 2)
			for _, p := range []*compiler.Program{full.program, small} {
				go func() {
					checker, text := a, decl
					if p == small {
						checker, text = b, alternate
					}
					ready <- struct{}{}
					<-start
					sym := checker.GetSymbolAtLocation(n)
					if sym == nil || len(sym.Declarations) != 1 || ast.GetSourceFileOfNode(sym.Declarations[0]) != p.GetSourceFile(leaf) {
						done <- fmt.Errorf("checker used the wrong declaration tree")
						return
					}
					at := uint32(strings.Index(text, "visit"))
					want := Site{Path: leaf, Range: Range{Start: Position{Character: at}, End: Position{Character: at + 5}}}
					for range 8 {
						var result MemberResult
						var ok bool
						if p == small {
							result, ok = queryMembers(ctx, p, file, []string{caller}, scope, q, "")
						} else {
							result, ok = full.Navigation(ctx, caller, q)
						}
						if !ok || len(result.Sites) != 1 || result.Sites[0] != want {
							done <- fmt.Errorf("got %v, want %v", result.Sites, want)
							return
						}
					}
					done <- nil
				}()
			}
			<-ready
			<-ready
			close(start)
			for range 2 {
				if err := <-done; err != nil {
					t.Error(err)
				}
			}
		})
	}
}
