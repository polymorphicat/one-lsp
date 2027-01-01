package tsbridge

import (
	"slices"
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/lsp/lsproto"
)

func TestMayReferToMemberName(t *testing.T) {
	for _, test := range []struct {
		source string
		want   bool
	}{
		{"// get a value\nconst s = 'get a value';", false},
		{"class Counter { get size() { return 0 } }", false},
		{"const { get: load } = box;", true},
		{"box[\"get\"]();", true},
		{"box. /* comment */ get ();", true},
		{"const alias = box?.get;", true},
		{"class Counter { get () {} }", true},
		{"const incomplete = box[", true},
	} {
		if got := MayReferTo("/client.ts", test.source, "get"); got != test.want {
			t.Errorf("%q: got %t, want %t", test.source, got, test.want)
		}
	}
}

func TestExtendableMember(t *testing.T) {
	for _, tc := range []struct {
		source               string
		js, incomplete, want bool
	}{
		{"obj.a§;", false, false, true},
		{"list[0]?.a§();", false, false, true},
		{"obj.a§;", false, true, false},
		{"obj.a§;", true, false, false},
		{"obj.a§();", true, false, true},
		{"obj.a§ = fn;", true, false, false},
		{"function g() { return obj.a§(); }", true, false, false},
		{"function g(): number { return obj.a§(); }", false, false, true},
		{"/** @returns {number} */ function g() { return obj.a§(); }", true, false, true},
		{"obj.a§ = 1;", false, false, false},
		{"obj.a§bc;", false, false, false},
		{"obj.a§.b;", false, false, false},
		{"fn(obj.a§);", false, false, false},
		{"import {a§} from './x';", false, false, false},
		{"const obj = {a§: 1};", false, false, false},
		{"const str = 'obj.a§';", false, false, false},
		{"obj.a§; const =", false, false, false},
	} {
		head, tail, _ := strings.Cut(tc.source, "§")
		path := "/main.ts"
		if tc.js {
			path = "/main.js"
		}
		file := parseBuffer(path, head+tail)
		q := MemberQuery{Offset: len(head), Prefix: "a", JavaScript: tc.js}
		list := &lsproto.CompletionList{IsIncomplete: tc.incomplete, Items: []*lsproto.CompletionItem{{Label: "alpha"}}}
		if got := extendableMember(file, q, list); got != tc.want {
			t.Errorf("%+v: extendable %t", tc, got)
		}
	}
}

func TestMayImplementMember(t *testing.T) {
	for _, test := range []struct {
		source string
		want   bool
	}{
		{"service.get(); const call = service?.get;", false},
		{"class Counter { get size() { return 0 } }", false},
		{"class Counter { get () {} }", true},
		{"class Counter { get = () => 1 }", true},
		{"class Counter { ['get']() {} }", true},
		{"const counter = { 'get'() {} }", true},
		{"const counter = { get }", true},
		{"fn({get() {}})", true},
		{"const incomplete = box[", true},
	} {
		if got := MayImplementMember("/client.ts", test.source, "get"); got != test.want {
			t.Errorf("%q: got %t, want %t", test.source, got, test.want)
		}
	}
}

func TestTypeScriptImplementationHeritageImports(t *testing.T) {
	const text = `import {Base} from "./base";
import {Special} from "./special";
import {Unrelated} from "./other";
class Active extends Base implements Special { trace() {} }`
	f := parseBuffer("/impl.ts", text)
	for _, test := range []struct {
		implementation bool
		want           []string
	}{
		{false, []string{"./base"}},
		{true, []string{"./base", "./special"}},
	} {
		got, _ := receiverImports(t.Context(), f, "trace", test.implementation)
		if !slices.Equal(got, test.want) {
			t.Errorf("implementation %t: imports %q, want %q", test.implementation, got, test.want)
		}
	}
}

func TestTypeScriptCallbackReceiverImports(t *testing.T) {
	const text = `import { register as listen } from "./listener";
import { Subscription } from "./subscription";
import type { Store } from "./direct";
import { ignored } from "./noise";
listen(event => event.trace());
Subscription.add({ run(s) { const value=s; value.trace() } });
function named(direct: Store) { direct.trace() }
ignored((x: { trace(): void }) => x.trace());
ignored(unrelated => unrelated.other());`
	f := parseBuffer("/view.ts", text)
	direct, contextual := receiverImports(t.Context(), f, "trace", false)
	if !slices.Equal(direct, []string{"./direct"}) || !slices.Equal(contextual, []string{"./listener", "./subscription"}) {
		t.Fatalf("receiver imports %v, callback imports %v", direct, contextual)
	}
	if _, extra := receiverImports(t.Context(), f, "trace", true); len(extra) != 0 {
		t.Fatalf("implementation query used callback imports %v", extra)
	}
}
