package tsbridge

import (
	"context"
	"maps"
	"strings"
	"testing"
)

func TestPreparedDefinitionsAuthorizedRead(t *testing.T) {
	const name = "/src/use.ts"
	const text = "export class Root { visit() {} }"
	source := text
	allowed, reads := true, 0
	scope := NewFileSet(map[string]string{name: ""})
	opts, _ := programOptions([]string{name}, "", false, scope, func(path string) (string, bool) {
		reads++
		return source, path == name && allowed
	}, false)
	key := referenceParseOptions(opts, name)
	root := &referenceRoot{options: key, text: text}
	scope.pending.Store(&preparedSources{roots: map[string]*referenceRoot{name: root}})
	host := preparedHost{opts.Host, scope}
	first := host.GetSourceFile(key)
	if first == nil || first.Text() != text || root.file.Load() != nil {
		t.Fatal("unexpected handling of an unfinished root")
	}
	ready := parseReferenceRoot(key, text)
	if ready == nil {
		t.Fatal("parse failed")
	}
	root.file.Store(ready)
	reads = 0
	if host.GetSourceFile(key) != ready || reads != 1 {
		t.Fatal("shared root requires an exact authorized read")
	}
	allowed = false
	if host.GetSourceFile(key) != nil {
		t.Fatal("denied current read bypassed")
	}
	allowed = true
	source = text + "//same path, changed bytes"
	if got := host.GetSourceFile(key); got == nil || got.Text() != source || got == ready {
		t.Fatal("stale source returned")
	}
	source = text
	different := key
	different.Path += ".other"
	if host.GetSourceFile(different) == ready {
		t.Fatal("reuse across different parse options")
	}
	scope.pending.Store(nil)
	if host.GetSourceFile(key) == ready {
		t.Fatal("retained project after build")
	}
}

func TestPreparedDefinitionsProjectLifecycle(t *testing.T) {
	for _, mode := range []string{"success", "cancel", "panic"} {
		t.Run(mode, func(t *testing.T) {
			input := scheduledReferenceInputs()
			scope := NewFileSet(maps.Clone(input))
			opts, host := referenceOptions(scheduledConfig, scope, NewFileSet(input), maxReferenceNodes)
			if host == nil {
				t.Fatal("no project")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var checked bool
			// The excluded model is an imported dependency. Its first load
			// requires at least one completed root to have reached the host.
			host.CompilerHost = &interruptReferenceHost{CompilerHost: host.CompilerHost, interrupt: func() {
				if checked {
					return
				}
				ready := scope.pending.Load()
				if ready == nil {
					return
				}
				for name, root := range ready.roots {
					file := root.file.Load()
					if file == nil {
						continue
					}
					read := func(n string) (string, bool) {
						text, ok := input[n]
						return text, ok
					}
					bounded, _ := programOptions([]string{name}, scheduledConfig, false, scope, read, false)
					independent := preparedHost{bounded.Host, scope}
					if independent.GetSourceFile(root.options) != file {
						return
					}
					off := strings.Index(input[name], "visit")
					result, ok := Members(ctx, []string{name}, scheduledConfig, scope, read, MemberQuery{
						Cache: &CompletionCache{}, Method: "textDocument/definition", Offset: off, At: Position{Character: uint32(off)},
					})
					checked = ok && len(result.Sites) == 1 && result.Sites[0].Path == scheduledModel
					switch mode {
					case "cancel":
						cancel()
					case "panic":
						panic("simulated interruption")
					}
					return
				}
			}}
			prog := buildReferenceProgram(ctx, opts, host, input)
			if !checked || (prog != nil) != (mode == "success") || scope.pending.Load() != nil {
				t.Fatalf("lookup %t, completed %t, retained %t", checked, prog != nil, scope.pending.Load() != nil)
			}
		})
	}
}
