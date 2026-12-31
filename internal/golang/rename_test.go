package golang

import "testing"

func TestRenameGoMethodsNamedMainOrInit(t *testing.T) {
	const src = `package main
type worker struct{}
func (worker) init() {}
func (worker) main() {}
func init() {}
func main() { w := worker{}; w.init(); w.main() }
`
	idx, uri := example(t, map[string]string{"go.mod": "module demo.dev\ngo 1.24", "run.go": src})
	u := uri("run.go")
	for _, tc := range []struct {
		cursor, name string
		method       bool
	}{
		{"(worker) |init", "start", true},
		{"w.|main()", "run", true},
		{"func |init()", "start", false},
		{"func |main()", "run", false},
	} {
		t.Run(tc.cursor, func(t *testing.T) {
			pos := mark(t, src, tc.cursor)
			target := idx.PrepareRename(u, pos)
			edits, err := idx.Rename(t.Context(), u, pos, tc.name)
			if tc.method {
				if target == nil || err != nil || len(edits[u]) != 2 {
					t.Errorf("method rename: target=%v edits=%v err=%v", target, edits, err)
				}
			} else if target != nil || err == nil || len(edits) > 0 {
				t.Errorf("should preserve special functions: target=%v edits=%v err=%v", target, edits, err)
			}
		})
	}
}

func TestRenameToInitOrMain(t *testing.T) {
	const src = `package main
type worker struct{}
func (worker) run() {}
func start() { worker{}.run() }
`
	idx, uri := example(t, map[string]string{"go.mod": "module demo.dev\ngo 1.24", "run.go": src})
	u := uri("run.go")
	for _, name := range []string{"main", "init"} {
		edits, err := idx.Rename(t.Context(), u, mark(t, src, "(worker) |run()"), name)
		if err != nil || len(edits[u]) != 2 {
			t.Errorf("legal method name %s rejected: %v %v", name, edits, err)
		}
		if edits, err := idx.Rename(t.Context(), u, mark(t, src, "func |start()"), name); err == nil || len(edits) > 0 {
			t.Errorf("rename silently introduced a special function %s: %v", name, edits)
		}
	}
}
