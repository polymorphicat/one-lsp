package server

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
)

// Reproduce the original two-file batch with the ordinary reader's file
// limit. This makes exhaustion independent of filesystem enumeration order.
func TestTypeScriptReceiverRetry(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	const model = "export interface Store { keep(): string }"
	const envelope = "import type {Store} from './model'; export interface Box { item: Store }"
	const app = `import type {Box} from './box';
import { get, yes, no } from './services';
declare const ready:Box;
function load(): Box {return ready}
load().item.keep();
get(yes).item.keep();
get(no).item.keep();
function local(load:()=>{item:{keep():string}}){load().item.keep()}`
	caller := filepath.ToSlash(filePath(write("use.ts", app)))
	target := filepath.ToSlash(filePath(write("model.ts", model)))
	dep := write("box.ts", envelope)
	write("services.ts", `import type {Box} from './box';
interface Token<T>{ value:T }
export declare const yes:Token<Box>;
export declare const no:Token<{item:{keep():string}}>;
export declare function get<T>(token:Token<T>):T;`)
	s := tsSession(t, root)
	s.ctx = t.Context()
	v := s.typeView()
	start := func(v *typeView) *tsInput {
		t.Helper()
		in, why := v.tsInput(filepath.FromSlash(target), false, model)
		if in == nil {
			t.Fatal(why)
		}
		return in
	}
	input := start(&v)
	first, _ := v.tsBoundedGraph(input, target, model, 2, tsInputLimit)
	at := strings.Index(model, "keep")
	q := tsbridge.MemberQuery{Method: "textDocument/references", At: tsbridge.Position{Character: uint32(at)}, Offset: at, CollectReceivers: func() bool { return first.limited }}
	initial, _ := tsbridge.Members(t.Context(), []string{target, caller}, "", first.files, first.read, q)
	if !first.limited || len(initial.Sites) != 0 || initial.ReferenceTarget.Path != target {
		t.Fatalf("unexpected first batch: %+v", initial)
	}
	groups := v.tsMissingReceivers(nil, first, initial.MissingReceivers)
	if len(groups) != 1 || groups[0].name != caller || len(groups[0].calls) != 3 {
		t.Fatalf("retry candidates %v", groups)
	}
	check := func(n int) *tsInput {
		t.Helper()
		view := s.typeView()
		got, g := view.tsRecheckReceivers(start(&view), initial.ReferenceTarget, model, "keep", q, groups)
		if g == nil || len(got) != n {
			t.Fatalf("expected %d sites, got %v", n, got)
		}
		for i, site := range got {
			if site.Path != caller || site.Range.Start.Line != uint32(i+4) {
				t.Fatal(got)
			}
		}
		return g
	}
	full := check(2)
	if again := v.tsMissingReceivers(nil, full, initial.MissingReceivers); len(again) > 0 {
		t.Fatalf("rescheduled resolved imports %v", again)
	}
	saved := newTSReferenceCache(initial.ReferenceTarget, input.config, target, q)
	if !saved.remember(full) || !saved.valid(&v, input, initial.ReferenceTarget, false) {
		t.Fatal("could not validate original inputs")
	}
	changed := strings.Replace(envelope, "item: Store", "item: {keep():string}", 1)
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: dep, Version: 1, Text: changed}})
	edited := s.typeView()
	if saved.valid(&edited, start(&edited), initial.ReferenceTarget, false) {
		t.Fatal("stale receiver dependency")
	}
	check(0)
	s.changeDocument("textDocument/didClose", params{Document: document{URI: dep}})
	check(2)

	canceled := s.typeView()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	canceled.ctx = ctx
	in := start(&canceled)
	canceled.betweenBatches = cancel
	canceled.read = func(string) []byte { t.Fatal("read after cancellation"); return nil }
	if hits, g := canceled.tsRecheckReceivers(in, initial.ReferenceTarget, model, "keep", q, groups); hits != nil || g != nil || ctx.Err() == nil {
		t.Fatal("did not stop at batch boundary")
	}
}

func TestTypeScriptReceiverRetryLimit(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	path := filepath.ToSlash(filePath(write("api.ts", "export interface Data { keep():void }")))
	write("dep.ts", "export {}")
	var paths []string
	for i := 0; i < tsReceiverRoots+3; i++ {
		name := fmt.Sprintf("consumer-%02d.ts", i)
		paths = append(paths, filepath.ToSlash(filePath(write(name, "import './dep';export {}"))))
	}
	s := tsSession(t, root)
	s.ctx = t.Context()
	v := s.typeView()
	in, why := v.tsInput(filepath.FromSlash(path), false, "")
	if in == nil {
		t.Fatal(why)
	}
	var tasks []tsbridge.MissingReceiver
	for i, name := range paths {
		if _, ok := in.read(name); !ok {
			t.Fatal("missing caller")
		}
		m := tsbridge.MissingReceiver{Call: tsbridge.ReceiverCall{Path: name}, Imports: []tsbridge.ReceiverImport{{File: path, Spec: "./dep"}}}
		tasks = append(tasks, m)
		if i == tsReceiverRoots+2 {
			m.Call.Offset = 5
			tasks = append(tasks, m)
		}
	}
	for _, spec := range []string{"./missing", "../outside", "external"} {
		task := tsbridge.MissingReceiver{Call: tsbridge.ReceiverCall{Path: paths[0]}, Imports: []tsbridge.ReceiverImport{{File: paths[0], Spec: spec}}}
		if got := v.tsMissingReceivers(nil, in, []tsbridge.MissingReceiver{task}); len(got) > 0 {
			t.Fatalf("scheduled invalid import %s", spec)
		}
	}
	got := v.tsMissingReceivers(nil, in, tasks)
	if len(got) != tsReceiverRoots || len(got[0].calls) != 2 || got[1].name != paths[0] {
		t.Fatalf("wrong priority: %v", got)
	}
}
