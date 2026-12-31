package jvm

import (
	"strings"
	"testing"
)

func TestJavaImplementationSignatures(t *testing.T) {
	const api = "package app; interface Task { void run(int n, String key); }"
	const java = `package app; class Worker implements Task {
		public void run(int n, java.lang.String key) {}
		public void run(String key, int n) {}
		public void run(Integer n, String key) {}
		private void run(int n, String[] keys) {}
	}`
	const kotlin = `package app
class Job : Task {
    override fun run(n: Int, key: String) {}
    fun run(n: Int?, key: String) {}
    fun run(n: Int, key: Int) {}
}
`
	const apiURI = "file:///src/Task.java"
	idx := workspace(t, map[string]string{apiURI: api, serviceURI: java, userURI: kotlin})
	want := map[string]Position{
		serviceURI: pos(t, java, "|run(int n, java"),
		userURI:    pos(t, kotlin, "override fun |run"),
	}
	got := idx.Implementations(apiURI, pos(t, api, "void |run"))
	if len(got) != len(want) {
		t.Fatalf("implementations = %+v, want only %v", got, want)
	}
	for _, loc := range got {
		if loc.Range.Start != want[loc.URI] {
			t.Errorf("unexpected implementation: %+v", loc)
		}
	}
}

func TestJavaOverloadRename(t *testing.T) {
	checkRename(t, "render", map[string]string{
		"Renderer.java": "package demo; interface Renderer { String render(int n); }",
		"View.java": `package demo; class View implements Renderer {
			@Override public String render(int n) { return ""; }
			public String |render(String title) { return title; }
		}`,
		"Other.java": `package demo; class Other {
			String render(String title) { return title; }
			String use(View v) { return v.render(1) + v.|render("x") + render("x"); }
		}`,
		"Caller.kt": `package demo
fun show(v: View, title: String) = v.|render(title) + v.render(3)
fun message(v: View): String {
    val text = "message"
    return v.|render(text)
}
`,
	})
	checkRename(t, "run", map[string]string{
		"Job.java": "class Job { void |run() {} void run(int n) {} void use() { |run(); run(2); } }",
	})
	checkRename(t, "write", map[string]string{
		"Base.java":  "class Base { void |write(int n) {} }",
		"Child.java": `class Child extends Base { void write(String s) {} void use() { |write(2); write("x"); } }`,
	})
	checkRename(t, "write", map[string]string{
		"Job.java": `class Job {
			void write(int n) {} void |write(Integer n) {}
			void use(Integer boxed) { write(2); |write(boxed); }
		}`,
	})
}

func TestJavaOverloadPackageIdentity(t *testing.T) {
	checkRename(t, "take", map[string]string{
		"one/Item.java": "package one; public class Item {}",
		"two/Item.java": "package two; public class Item {}",
		"Store.java":    "import one.Item; class Store { void |take(Item x) {} void take(two.Item y) {} }",
		"Caller.java":   "import two.Item; class Caller { void use(Store s, one.Item x, Item y) { s.|take(x); s.take(y); } }",
	})
}

func TestJavaOverloadUnsafeEdits(t *testing.T) {
	const api = `interface Task { void run(int n); }
class Worker implements Task {
	public void run(int n) {}
	public void run(String s) {}
	public void stop() {}
}`
	const caller = "file:///src/Caller.java"
	const use = `class Caller { void use(Worker w) { w.run("x"); } }`
	idx := workspace(t, map[string]string{serviceURI: api, caller: use})
	unsafe := func(mark, name string) {
		t.Helper()
		if _, _, sites, err := idx.RenameSites(t.Context(), serviceURI, pos(t, api, mark), name); err == nil || len(sites) != 0 {
			t.Fatalf("unsafe rename of %s to %s: %v, %v", mark, name, sites, err)
		}
	}
	unsafe("void |run(String", "stop")
	unsafe("public void |run(int", "go")
	unsafe("Task { void |run(int", "go")
	selected := pos(t, api, "void |run(String")
	if refs := idx.References(serviceURI, selected, false); len(refs) != 1 || refs[0].URI != caller {
		t.Fatalf("string references before edit: %v", refs)
	}
	if err := idx.Update(caller, []byte(strings.Replace(use, `"x"`, "missing()", 1))); err != nil {
		t.Fatal(err)
	}
	unsafe("void |run(String", "go")
	if err := idx.Update(caller, []byte(strings.Replace(use, `"x"`, "5", 1))); err != nil {
		t.Fatal(err)
	}
	if refs := idx.References(serviceURI, selected, false); len(refs) != 0 {
		t.Errorf("stale references after edit: %v", refs)
	}
	if _, _, sites, err := idx.RenameSites(t.Context(), serviceURI, selected, "go"); err != nil || len(sites) != 1 || sites[0].URI != serviceURI {
		t.Errorf("stale edits after change: %v, %v", sites, err)
	}
}

func TestJavaHidingIsNotImplementation(t *testing.T) {
	const src = `class Base {
		private void hidden(String text) {}
		public static void log(int n) {}
	}
	class Child extends Base {
		public void hidden(String text) {}
		public static void log(int n) {}
	}`
	idx := workspace(t, map[string]string{serviceURI: src})
	for _, marker := range []string{"private void |hidden", "static void |log"} {
		if targets := idx.Implementations(serviceURI, pos(t, src, marker)); len(targets) != 0 {
			t.Errorf("unexpected implementation of %s: %v", marker, targets)
		}
	}
}

func TestJavaOverloadSharedImport(t *testing.T) {
	const lib = `package api; public class Service {
		public static void run(String message) {}
		public static void run(int count) {}
	}`
	const use = `import static api.Service.run; class Caller { void use(){ run("m"); run(1); } }`
	idx := workspace(t, map[string]string{serviceURI: lib, "file:///src/Caller.java": use})
	_, _, sites, err := idx.RenameSites(t.Context(), serviceURI, pos(t, lib, "|run(String"), "send")
	if err == nil || len(sites) != 0 {
		t.Fatalf("unsafe rewrite of shared import: %v, %v", sites, err)
	}
}
