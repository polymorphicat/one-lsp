package tsbridge

import (
	"slices"
	"strings"
	"testing"
)

func TestTypeScriptReceiverRecheck(t *testing.T) {
	const model = "export interface Store { keep():string }"
	const app = `import type { Box as Result } from './box';
import { service,primary,other } from './services';
declare const ready:Result;
function load():Result { return ready }
load().item.keep();
service(primary).item.keep();
service(other).item.keep();
function shadow(load:()=>{item:{keep():string}}) { load().item.keep() }
declare const unknown: any;
unknown.keep();
declare const mixed: Result | {item:{keep():string}};
mixed.item.keep();`
	sources := map[string]string{
		"/model.ts": model,
		"/use.ts":   app,
		"/box.ts":   "import type {Store} from './model'; export interface Box { item: Store }",
		"/services.ts": `import {Box} from './box';
interface Token<T>{value:T}
export declare const primary:Token<Box>;
export declare const other:Token<{item:{keep():string}}>;
export declare function service<T>(token:Token<T>):T;`,
	}
	names := map[string]string{}
	for name := range sources {
		names[name] = ""
	}
	files := NewFileSet(names)
	roots := []string{"/model.ts", "/use.ts"}
	pos := strings.Index(model, "keep")
	q := MemberQuery{Method: "textDocument/references", At: Position{Character: uint32(pos)}, Offset: pos, CollectReceivers: func() bool { return true }}
	run := func(limited bool) MemberResult {
		result, _ := Members(t.Context(), roots, "", files, func(name string) (string, bool) {
			if limited && (name == "/box.ts" || name == "/services.ts") {
				return "", false
			}
			src, ok := sources[name]
			return src, ok
		}, q)
		return result
	}
	first := run(true)
	if len(first.Sites) != 0 || first.ReferenceTarget.Path != "/model.ts" {
		t.Fatal(first)
	}
	for _, m := range first.MissingReceivers {
		if m.Call.Path != "/use.ts" || len(m.Imports) == 0 {
			t.Fatal(m)
		}
		q.ReceiverCalls = append(q.ReceiverCalls, m.Call)
	}
	for _, entry := range []string{"load().item.keep()", "service(primary).item.keep()", "service(other).item.keep()"} {
		offset := strings.Index(app, entry) + strings.Index(entry, "keep")
		if !slices.Contains(q.ReceiverCalls, ReceiverCall{"/use.ts", offset}) {
			t.Fatalf("missed %s in %v", entry, first.MissingReceivers)
		}
	}
	// Even if scheduled, dynamic, shadowed and mixed receivers are not proof.
	for _, offset := range []int{strings.LastIndex(app, "load().item.keep()") + len("load().item."), strings.Index(app, "unknown.keep()") + len("unknown."), strings.LastIndex(app, "keep()")} {
		q.ReceiverCalls = append(q.ReceiverCalls, ReceiverCall{"/use.ts", offset})
	}
	q.CollectReceivers = nil
	complete := run(false)
	if complete.ReferenceTarget != first.ReferenceTarget || len(complete.Sites) != 2 {
		t.Fatal(complete)
	}
	for i, s := range complete.Sites {
		if s.Path != "/use.ts" || s.Range.Start.Line != uint32(i+4) {
			t.Fatal(complete.Sites)
		}
	}
	sources["/box.ts"] = "export interface Box { item: {keep():string} }"
	if got := run(false); len(got.Sites) != 0 {
		t.Fatalf("reused old declaration after edit %v", got.Sites)
	}
}
