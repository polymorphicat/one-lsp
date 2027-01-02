package tsbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/vfs"
)

// Stop at the full host's first exact-byte check for a completed parse.
// Once the program is built, its normal FS call in newLanguageService
// instead marks entry into each whole-program definition request.
type overlapHost struct {
	compiler.CompilerHost
	files        vfs.FS
	onDefinition func()
}

func (h *overlapHost) FS() vfs.FS {
	if h.onDefinition != nil {
		h.onDefinition()
	}
	return h.files
}

type overlapFiles struct {
	vfs.FS
	stopAt  string
	once    sync.Once
	onReady func()
}

func (f *overlapFiles) ReadFile(name string) (string, bool) {
	if name == f.stopAt {
		f.once.Do(f.onReady)
	}
	return f.FS.ReadFile(name)
}

func TestPreparedDefinitionsOverlap(t *testing.T) {
	const config = "/race/tsconfig.json"
	const caller = "/race/caller.ts"
	const model = "/race/model.ts"
	const version = "/race/version.ts"
	const body = "export class Choice<T> { /** keep the value */ visit(value:T): T { return value } }"
	const call = "import { box } from './model'; box.visit(1)"
	const middle = "import { Choice } from './version'; export const box = new Choice<number>()"
	texts := map[string]string{caller: call, model: middle, version: body}
	names := []string{"version.ts", "model.ts", "caller.ts"}
	for i := range 48 {
		file := fmt.Sprintf("f%02d.ts", i)
		names = append(names, file)
		texts["/race/"+file] = call
	}
	list, err := json.Marshal(names)
	if err != nil {
		t.Fatal(err)
	}
	texts[config] = fmt.Sprintf("{\"compilerOptions\":{\"strict\":true,\"noLib\":true},\"files\":%s}", list)
	scope := NewFileSet(maps.Clone(texts))
	files := NewFileSet(maps.Clone(texts))
	opts, host := referenceOptions(config, scope, files, maxReferenceNodes)
	if host == nil || len(opts.Config.FileNames()) != len(names) {
		t.Fatal("missing project roots")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	ready, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	fs := &overlapFiles{FS: host.CompilerHost.FS(), stopAt: model, onReady: func() {
		close(ready)
		select {
		case <-release:
		case <-ctx.Done():
		}
	}}
	probe := &overlapHost{CompilerHost: host.CompilerHost, files: fs}
	host.CompilerHost = probe
	built := make(chan *compiler.Program, 1)
	go func() { built <- buildReferenceProgram(ctx, opts, host, texts) }()
	select {
	case <-ready:
	case <-built:
		t.Fatal("the full host did not reach the published model")
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	pending := scope.pending.Load()
	if pending == nil || pending.roots[model] == nil {
		t.Fatal("no in-flight parse map")
	}
	shared := pending.roots[model].file.Load()
	if shared == nil {
		t.Fatal("model not published before host read")
	}
	cache := &CompletionCache{}
	offset := strings.Index(call, "visit")
	q := MemberQuery{Method: "textDocument/definition", Offset: offset, At: Position{Character: uint32(offset)}, Cache: cache}
	// preparedHost loads the completed pointer before issuing this read.
	// Releasing here permits full resolution and bounded checking to overlap.
	bounded := func(read func(string) (string, bool)) (MemberResult, bool) {
		return Members(ctx, []string{caller}, config, scope, read, q)
	}
	check := func(which string, res MemberResult, ok bool, text string) {
		t.Helper()
		start := uint32(strings.Index(text, "visit"))
		want := Site{Path: version, Range: Range{Start: Position{Character: start}, End: Position{Character: start + 5}}}
		if !ok || len(res.Sites) != 1 || res.Sites[0] != want {
			t.Fatalf("%s got %v (%t), want %v", which, res.Sites, ok, want)
		}
	}
	first, ok := bounded(func(n string) (string, bool) {
		if n == model {
			unblock()
		}
		s, found := texts[n]
		return s, found
	})
	unblock()
	prog := <-built
	if prog == nil || host.incomplete.Load() || scope.pending.Load() != nil {
		t.Fatal("unexpected project lifecycle")
	}
	project := &ReferenceProject{program: prog, files: files, config: config, scope: scope, host: host}
	check("during construction", first, ok, body)
	key := shared.ParseOptions()
	if prog.GetSourceFile(model) != shared || cache.dependencies[key] != shared {
		t.Fatal("programs did not actually reuse the same bound model")
	}

	// The session normally serializes these operations. Exercise the
	// stronger case of both independent checkers being active on the
	// identical model. A different leaf version must not contaminate
	// the other program's symbols. No worker shares a cache or a checker.
	type answer struct {
		result MemberResult
		ok     bool
	}
	for i := range 12 {
		leaf := strings.Repeat(" ", 7+i) + body
		if i%3 == 2 {
			leaf = body
		}
		inFull, inBounded := make(chan struct{}), make(chan struct{})
		wait := func(ch chan struct{}) {
			select {
			case <-ch:
			case <-ctx.Done():
			}
		}
		probe.onDefinition = sync.OnceFunc(func() { close(inFull); wait(inBounded) })
		entered := sync.OnceFunc(func() { close(inBounded); wait(inFull) })
		update := func(n string) (string, bool) {
			if n == model {
				entered()
			}
			if n == version {
				return leaf, true
			}
			s, found := texts[n]
			return s, found
		}
		done := make(chan answer, 1)
		go func() {
			fullQuery := q
			fullQuery.Cache = nil
			result, success := project.Navigation(ctx, caller, fullQuery)
			done <- answer{result, success}
		}()
		part, success := bounded(update)
		all := <-done
		if ctx.Err() != nil {
			t.Fatal("requests failed to rendezvous", ctx.Err())
		}
		select {
		case <-inFull:
		default:
			t.Fatal("whole-project request did not enter")
		}
		select {
		case <-inBounded:
		default:
			t.Fatal("bounded request did not enter")
		}
		check("full", all.result, all.ok, body)
		check("bounded", part, success, leaf)
		if cache.dependencies[key] != shared || prog.GetSourceFile(model) != shared {
			t.Fatal("shared model unexpectedly replaced")
		}
	}
}
