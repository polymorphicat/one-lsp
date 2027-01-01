package jvm

import (
	"slices"
	"strings"
	"testing"
)

func TestGroovyNavigation(t *testing.T) {
	const lib = "file:///src/Greeter.groovy"
	const main = "file:///src/App.groovy"
	const java = "file:///src/JavaApi.java"
	files := map[string]string{
		lib: `package demo
trait Base { String inherited() { return "ok" } }
class Greeter implements Base {
    String title
    static int scale(int n) { return n * 2 }
    String greet(String who = 'world') { return "$title $who" }
    Greeter next() { return this }
}`,
		java: `package api;
import demo.Greeter;
public class JavaApi {
    public static String use(Greeter g) {
        g.setTitle("friend");
        return g.getTitle() + g.greet("name") + Greeter.scale(7);
    }
    public static Greeter create() { return new Greeter(); }
    public String getLabel() { return "java"; }
}`,
		main: `package app
import demo.Greeter as G
import static demo.Greeter.scale as twice
import api.JavaApi
class App {
    def run(G typed, JavaApi api) {
        def service = new G()
        def result = service?.next().greet('Kit')
        typed.inherited()
        service.title = 'name'
        println "😺 $service.title"
        [1].each { G local -> local.greet() }
        api.label
        JavaApi.create().greet('Ada')
        demo.Greeter.scale(1)
        twice(2)
        return G.scale(3)
    }
}`,
		"file:///src/Wrong.groovy": "package wrong\nclass Greeter { static int scale(int n) { return 0 } }",
	}
	idx := workspace(t, files)
	for uri := range files {
		if idx.Partial(uri) {
			t.Fatalf("%s: %+v", uri, idx.Problems(uri))
		}
	}
	for _, c := range []struct{ from, mark, to, decl string }{
		{main, "import demo.|Greeter", lib, "class |Greeter"},
		{main, "new |G", lib, "class |Greeter"},
		{main, "run(|G typed", lib, "class |Greeter"},
		{main, "service?.|next", lib, "Greeter |next"},
		{main, "next().|greet", lib, "String |greet"},
		{main, "typed.|inherited", lib, "String |inherited"},
		{main, "service.|title =", lib, "String |title"},
		{main, "$|service", main, "def |service"},
		{main, "$service.|title", lib, "String |title"},
		{main, "-> |local", main, "G |local"},
		{main, "local.|greet", lib, "String |greet"},
		{main, "api.|label", java, "String |getLabel"},
		{main, "JavaApi.|create", java, "Greeter |create"},
		{main, "create().|greet", lib, "String |greet"},
		{main, "demo.Greeter.|scale(1)", lib, "int |scale"},
		{main, "|twice(2)", lib, "int |scale"},
		{main, "G.|scale(3)", lib, "int |scale"},
		{lib, "$|who", lib, "String |who"},
		{lib, "$|title", lib, "String |title"},
		{java, "Greeter.|scale", lib, "int |scale"},
		{java, "g.|setTitle", lib, "String |title"},
		{java, "g.|getTitle", lib, "String |title"},
		{java, "g.|greet", lib, "String |greet"},
	} {
		at, want := pos(t, files[c.from], c.mark), pos(t, files[c.to], c.decl)
		got := idx.Definition(c.from, at)
		if len(got) != 1 || got[0].URI != c.to || got[0].Range.Start != want {
			t.Errorf("%s %s: %+v want %s %v", c.from, c.mark, got, c.to, want)
			continue
		}
		if !slices.ContainsFunc(idx.References(c.to, want, false), func(l Location) bool { return l.URI == c.from && l.Range.Contains(at) }) {
			t.Errorf("missing reverse reference %s %s", c.from, c.mark)
		}
	}
	if h := idx.Hover(main, pos(t, files[main], "G.|scale")); h == nil || !strings.Contains(h.Contents, "groovy\nstatic int scale(int n)") {
		t.Fatalf("hover: %+v", h)
	}
	for _, c := range []struct{ mark, want, avoid string }{
		{"G.sca|le", "scale", "greet"},
		{"service?.ne|xt", "next", ""},
		{"typed.in|herited", "inherited", ""},
	} {
		got := idx.Complete(main, files[main], pos(t, files[main], c.mark))
		if !slices.ContainsFunc(got, func(i Completion) bool { return i.Label == c.want }) || slices.ContainsFunc(got, func(i Completion) bool { return i.Label == c.avoid }) {
			t.Errorf("%s %+v", c.mark, got)
		}
	}
}

func TestGroovyDynamicReceiversAndShadowing(t *testing.T) {
	const uri = "file:///src/App.groovy"
	const src = `package demo
def outer = new Worker()
def helper() { outer.work() }
class Worker {
    String work() { "ok" }
    String pick(int x) { "number" }
    String pick(String x) { "text" }
    def run(def unknown) {
        unknown.work()
        unknown?.work()
        unknown[0].work()
        unknown*.work()
        unknown."work"()
        def m = [work: 1]
        Worker.work()
        def x = new Worker()
        x = unknown
        x.work()
        pick(unknown)
        configure { work() }
        // unknown.work()
        println 'work()'
    }
}
outer.work()
`
	idx := workspace(t, map[string]string{uri: src, "file:///src/Other.groovy": "package other\nclass Worker { static int work() { 0 } }"})
	if idx.Partial(uri) {
		t.Fatal(idx.Problems(uri))
	}
	for _, mark := range []string{"helper() { |outer", "unknown.|work", "unknown?.|work", "unknown[0].|work", "unknown*.|work", `unknown."|work`, "[|work:", "Worker.|work", "x.|work", "|pick(unknown)", "configure { |work", "// unknown.|work", "'|work()'"} {
		if hits := idx.Definition(uri, pos(t, src, mark)); len(hits) > 0 {
			t.Errorf("guessed %s: %+v", mark, hits)
		}
	}
	if hits := idx.Definition(uri, pos(t, src, "\nouter.|work")); len(hits) != 1 || hits[0].Range.Start != pos(t, src, "String |work()") {
		t.Error(hits)
	}
}

func TestGroovyRename(t *testing.T) {
	checkRename(t, "scale", map[string]string{
		"Greeter.groovy": "package demo\nclass Greeter { static int |scale(int n) { n * 2 } }",
		"App.groovy":     "package demo\nclass App { static int run() { return Greeter.|scale(7) } }",
		"Other.java":     "package app; import demo.Greeter; class Other { int value(){ return Greeter.|scale(7); } }",
	})
	checkRename(t, "value", map[string]string{
		"build.gradle": `def |value = 'local'
tasks.register("hello") {
    println "😺 $|value and ${|value}"
    println |value
}`,
	})
	const uri = "file:///src/Unsafe.groovy"
	for _, src := range []string{
		"class A { int foo(int n) {n}; int foo(String n) {1} }",
		"class A { int foo(int n) {n}; void run(def a) { a.foo(1) } }",
		"class A { int foo(int n) {n}; void run() { this.'foo'(1) } }",
		"class A { int foo(int n) {n}; int taken(int n) {n} }",
	} {
		idx := workspace(t, map[string]string{uri: src})
		if _, _, _, err := idx.RenameSites(t.Context(), uri, pos(t, src, "int |foo"), "taken"); err == nil {
			t.Errorf("unsafe rename: %s", src)
		}
	}
}

func TestGroovyStaticDiagnostics(t *testing.T) {
	const uri = "file:///src/App.groovy"
	const lib = "package demo\nclass Greeter { static int scale(int n) { return n * 2 }; static int size(String s) { return 1 } }"
	for _, tc := range []struct{ annotation, body, code string }{
		{"@CompileStatic", `return Greeter.scale("bad")`, "jvm.argument"},
		{"@TypeChecked", `int x = 'bad'; return x`, "jvm.assignment"},
		{"@groovy.transform.CompileStatic", `return "oops"`, "jvm.return"},
		{"@CompileStatic", "return Greeter.scale(42)", ""},
		{"@CompileStatic", "return Greeter.scale(true)", "jvm.argument"},
		{"@CompileStatic", "return Greeter.size(42)", "jvm.argument"},
		{"@CompileStatic", "String s = 42; boolean b = 'yes'; return 1", ""},
		{"@CompileStatic", "return unknown.scale('bad')", ""},
		{"", "return Greeter.scale('bad')", ""},
		{"@CompileStatic(TypeCheckingMode.SKIP)", "return Greeter.scale('bad')", ""},
		{"@CompileDynamic", "return Greeter.scale('bad')", ""},
	} {
		src := "package demo\nimport groovy.transform.*\n" + tc.annotation + " class App { static int run() { " + tc.body + " } }"
		idx := workspace(t, map[string]string{uri: src, "file:///src/Greeter.groovy": lib})
		if idx.Partial(uri) {
			t.Fatal(src, idx.Problems(uri))
		}
		got := idx.TypeProblems(t.Context(), uri, []byte(src))
		if tc.code == "" && len(got) > 0 || tc.code != "" && (len(got) != 1 || got[0].Code != tc.code || got[0].Range.Start.Line != 2) {
			t.Errorf("%s: %+v", src, got)
		}
	}
}

func TestGroovyOverloadsAndReceivers(t *testing.T) {
	const uri = "file:///src/Use.groovy"
	const src = `package demo
class T { def ping() { } }
class Box<T> {
    T get() { return null }
    void check(T value) { value.ping() }
}
class Worker {
    void ping() {}
    String pick(int i) { "number" }
    String pick(String s) { "text" }
    void run(Worker it, Box<Worker> box) {
        Worker one, two
        two.ping()
        pick('s')
        pick(1)
        [1].each { it.ping() }
        [1].each { -> it.ping() }
        box.get().ping()
        def first = this.&ping
        def second = this::ping
    }
}`
	idx := workspace(t, map[string]string{uri: src})
	if idx.Partial(uri) {
		t.Fatal(idx.Problems(uri))
	}
	for _, tc := range []struct{ site, decl string }{
		{"value.|ping", ""},
		{"two.|ping", "void |ping"},
		{"|pick('s')", "String |pick(String"},
		{"|pick(1)", "String |pick(int"},
		{"each { it.|ping", ""},
		{"-> it.|ping", "void |ping"},
		{"get().|ping", "void |ping"},
		{"this.&|ping", "void |ping"},
		{"this::|ping", "void |ping"},
	} {
		hits := idx.Definition(uri, pos(t, src, tc.site))
		if tc.decl == "" && len(hits) > 0 || tc.decl != "" && (len(hits) != 1 || hits[0].Range.Start != pos(t, src, tc.decl)) {
			t.Errorf("%s: %+v want %s", tc.site, hits, tc.decl)
		}
	}
}

func TestGroovyAmbiguousOwnersAndGradleLinks(t *testing.T) {
	const app = "file:///repo/app/Use.groovy"
	const build = "file:///repo/build.gradle"
	const settings = "file:///repo/settings.gradle"
	files := map[string]string{
		app:                              "package app\nimport demo.Config\nclass Use { def run(Config c) { c.work() } }",
		"file:///repo/one/Config.groovy": "package demo\nclass Config { def work() {} }",
		"file:///repo/two/Config.groovy": "package demo\nclass Config { def other() {} }",
		settings:                         "include ':sub'",
		build: `project(':sub') {}
project(':sub') {}
tasks.register('job')
tasks.create('job')
tasks.named('job')
def project = { path -> path }
project(':app')
`,
		"file:///repo/app/build.gradle": "plugins {}",
	}
	idx := workspace(t, files)
	for _, tc := range []struct{ uri, mark string }{
		{app, "import demo.|Config"},
		{app, "c.|work"},
		{settings, "'|:sub"},
		{build, "named('|job"},
		{build, "project('|:app"},
	} {
		if got := idx.Definition(tc.uri, pos(t, files[tc.uri], tc.mark)); len(got) > 0 {
			t.Errorf("%s: %+v", tc.mark, got)
		}
	}
}

func TestGroovyStaticPredicateReferences(t *testing.T) {
	const uri = "file:///src/Check.groovy"
	const src = `package sample
import java.lang.reflect.Method
import groovy.lang.MetaClass

class Check {
    static boolean matches(List values, Method op, MetaClass meta) {
        return values.any { item -> valid(item) } &&
               op.parameterTypes.every { valid(it) } &&
               meta.methods.any { method -> valid(method) }
    }
    static boolean valid(Object value) {
        if (value instanceof List) {
            List nested = value as List
            return nested.every { valid(it) }
        }
        return value != null
    }
    static boolean test(Closure valid) {
        return [1].any { valid(it) }
    }
}
class Noise {
    static boolean valid(Object value) { false }
    static boolean check() { [1].every { valid(it) } }
}`
	idx := workspace(t, map[string]string{uri: src})
	if idx.Partial(uri) {
		t.Fatal(idx.Problems(uri))
	}
	target := pos(t, src, "static boolean |valid(Object value)")
	refs := idx.References(uri, target, false)
	want := []string{
		"item -> |valid(item)",
		"parameterTypes.every { |valid(it)",
		"method -> |valid(method)",
		"nested.every { |valid(it)",
	}
	if len(refs) != len(want) {
		t.Fatalf("predicate references: %+v", refs)
	}
	for i, mark := range want {
		at := pos(t, src, mark)
		if refs[i].Range.Start != at || refs[i].URI != uri {
			t.Errorf("%s: %+v", mark, refs[i])
		}
		if got := idx.Definition(uri, at); len(got) != 1 || got[0].Range.Start != target {
			t.Errorf("%s resolved to %+v", mark, got)
		}
	}
	for _, c := range []struct{ use, decl string }{
		{"[1].any { |valid(it)", "Closure |valid"},
		{"[1].every { |valid(it)", "class Noise {\n    static boolean |valid"},
	} {
		if got := idx.Definition(uri, pos(t, src, c.use)); len(got) != 1 || got[0].Range.Start != pos(t, src, c.decl) {
			t.Errorf("%s resolved to %+v", c.use, got)
		}
	}
}

func TestGroovyPredicateUncertainDispatch(t *testing.T) {
	const uri = "file:///src/Check.groovy"
	const src = `package sample
import java.util.Map
class Other {
    boolean valid(Object arg) { false }
    boolean any(Closure check) {
        check.delegate = this
        check.resolveStrategy = Closure.DELEGATE_FIRST
        return check(0)
    }
}
class Check {
    static boolean valid(Object arg) { true }
    static boolean pick(String arg) { true }
    static boolean pick(Integer arg) { false }
    static void inspect(List items, Other custom, def unknown, Map options) {
        custom.any { valid(it) }
        unknown.any { valid(it) }
        unknown.items.every { valid(it) }
        options.items.any { valid(it) }
        items.each { valid(it) }
        items.any { outer -> [outer].every { valid(it) } }
        items.every { delegate = custom; resolveStrategy = Closure.DELEGATE_FIRST; valid(it) }
        items.any { setDelegate(custom); setResolveStrategy(Closure.DELEGATE_ONLY); valid(it) }
        items.any { pick(it) }
        def callback = { valid(it) }
    }
    void instance(List items) { items.any { valid(it) } }
}`
	idx := workspace(t, map[string]string{uri: src})
	if idx.Partial(uri) {
		t.Fatal(idx.Problems(uri))
	}
	for _, use := range []string{
		"custom.any { |valid", "unknown.any { |valid", "unknown.items.every { |valid",
		"options.items.any { |valid", "items.each { |valid", "[outer].every { |valid", "DELEGATE_FIRST; |valid",
		"DELEGATE_ONLY); |valid", "items.any { |pick", "callback = { |valid",
		"instance(List items) { items.any { |valid",
	} {
		if got := idx.Definition(uri, pos(t, src, use)); len(got) != 0 {
			t.Errorf("guessed %s: %+v", use, got)
		}
	}
	if refs := idx.References(uri, pos(t, src, "static boolean |valid"), false); len(refs) != 0 {
		t.Errorf("unexpected predicate references: %+v", refs)
	}
}

func TestGroovyCustomPredicateReceiver(t *testing.T) {
	const uri = "file:///src/Check.groovy"
	const body = `
class Check {
    static boolean valid(Object arg) { true }
    static boolean test(List values) {
        values.any { valid(it) }
    }
}`
	const receiver = `
class List {
    boolean valid(Object arg) { false }
    boolean any(Closure test) {
        test.delegate = this
        test.resolveStrategy = Closure.DELEGATE_ONLY
        test(1)
    }
}`
	for name, src := range map[string]string{
		"later class":  "package sample\n" + body + receiver,
		"import alias": "package sample\nimport custom.Bag as List\n" + body,
	} {
		t.Run(name, func(t *testing.T) {
			idx := workspace(t, map[string]string{
				uri: src, "file:///src/Bag.groovy": "package custom\n" + strings.Replace(receiver, "class List", "class Bag", 1),
			})
			if idx.Partial(uri) {
				t.Fatal(idx.Problems(uri))
			}
			if got := idx.Definition(uri, pos(t, src, "values.any { |valid")); len(got) != 0 {
				t.Errorf("custom predicate resolved to %+v", got)
			}
			if refs := idx.References(uri, pos(t, src, "static boolean |valid"), false); len(refs) != 0 {
				t.Errorf("guessed custom receiver: %+v", refs)
			}
		})
	}
}
