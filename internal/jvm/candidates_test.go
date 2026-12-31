package jvm

import (
	"slices"
	"testing"
)

func TestReferenceSpellingSelection(t *testing.T) {
	const java = `package api;
 final class Task {
    static void start() {}
    static String getName() { return "x"; }
    void stop() {}
 }
 class Parent { static void inherited() {} }`
	const kt = "package api\nfun parse(x: Int) = x\nfun String.convert() = this\n"
	idx := workspace(t, map[string]string{serviceURI: java, userURI: kt})
	for _, tt := range []struct{ uri, src, mark, want string }{
		{serviceURI, java, "void |start", "start"},
		{serviceURI, java, "String |getName", ""},
		{serviceURI, java, "void |stop", ""},
		{serviceURI, java, "void |inherited", ""},
		{userURI, kt, "fun |parse", "parse"},
		{userURI, kt, "String.|convert", ""},
	} {
		if got := idx.ReferenceName(tt.uri, pos(t, tt.src, tt.mark)); got != tt.want {
			t.Errorf("%s: got %q want %q", tt.mark, got, tt.want)
		}
	}
}

func TestDeclarationHints(t *testing.T) {
	for _, tt := range []struct{ path, src, name string }{
		{"More.java", "class Factory {} class Another {}", "Another"},
		{"Other.kt", "package foo\nobject 工厂 {}", "工厂"},
		{"More.scala", "trait Store", "Store"},
	} {
		if got, ok := DeclarationHints(tt.path, []byte(tt.src)); !ok || !slices.Contains(got, tt.name) {
			t.Errorf("%s: %q", tt.path, got)
		}
	}
	if _, ok := DeclarationHints("More.java", []byte("class /* comment */ Factory {}")); ok {
		t.Fatal("expected full parse")
	}
}

func TestKotlinDeclarationHintsDistinguishReceiverAndMethod(t *testing.T) {
	src := "fun ApplicationCall.fetch() = 1\nfun `test description`() {}"
	got, ok := DeclarationHints("File.kt", []byte(src))
	if !ok || !slices.Equal(got, []string{"fetch", "test description"}) {
		t.Fatal(got, ok)
	}
}

func TestReferenceCandidatesRemainSessionLocalAndResolveLiveBindings(t *testing.T) {
	const target = "file:///src/Target.kt"
	const caller = "file:///src/Caller.kt"
	const api = "package api\nfun fetch() = 1"
	const use = "package app\nimport api.fetch as getValue\nval x = getValue()"
	first := workspace(t, map[string]string{target: api, caller: use})
	second := New()
	second.Attach(first.DiskFile(target))
	second.Attach(first.DiskFile(caller))
	at := pos(t, api, "fun |fetch")
	first.ReferenceOwners(target, at)
	want := first.References(target, at, false)
	if len(want) != 2 || !want[1].Range.Contains(pos(t, use, "= |getValue")) {
		t.Fatalf("expected import and alias invocation, got %+v", want)
	}
	if got := second.References(target, at, true); len(got) != 3 {
		t.Fatal(got)
	}
	if err := first.Update(caller, []byte("package app\nval x = 0")); err != nil {
		t.Fatal(err)
	}
	if got := first.References(target, at, false); len(got) != 0 {
		t.Fatalf("stale alias after edit: %+v", got)
	}
	if got := second.References(target, at, false); !slices.Equal(got, want) {
		t.Fatalf("other session changed: %+v", got)
	}
	second.Remove(caller)
	if len(second.lastRefs.files) != 1 {
		t.Fatal("removed file retained by reference candidates")
	}
}

func TestKotlinDirectCallChecksArityAndReceiver(t *testing.T) {
	const target = "file:///src/Parser.kt"
	const source = "package api\nfun parse(x: Int) = x\nfun parse(x: Int, y: Int) = y"
	const caller = "package app\nimport api.parse as read\nfun test() = read(1)"
	idx := workspace(t, map[string]string{target: source, userURI: caller})
	at := pos(t, caller, "= |read")
	path, name := idx.KotlinCall(userURI, at)
	if path != "api.parse" || name != "parse" || !idx.KotlinCallHit(userURI, at, path) {
		t.Fatalf("import alias or arity lost: %q %q", path, name)
	}
	if err := idx.Update(target, []byte(source+"\nfun parse(x: String) = x")); err != nil {
		t.Fatal(err)
	}
	if idx.KotlinCallHit(userURI, at, path) {
		t.Fatal("same-arity overload needs normal dependency resolution")
	}
	for _, src := range []string{
		"package api\nfun String.test() = parse(1)",
		"package api\nclass A : Parent() { fun test() = parse(1) }",
		"package api\nfun test() = obj.parse(1)",
	} {
		if err := idx.Update(userURI, []byte(src)); err != nil {
			t.Fatal(err)
		}
		if _, name := idx.KotlinCall(userURI, pos(t, src, "|parse(1)")); name != "" {
			t.Errorf("receiver may supply a shadowing declaration in %q", src)
		}
	}
}
