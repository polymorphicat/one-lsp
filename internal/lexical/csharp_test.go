package lexical

import (
	"crypto/sha256"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func csAt(text, needle string) protocol.Position {
	return renamePosition(text[:strings.Index(text, needle)])
}

func namespaceProject(t *testing.T, sources map[string]string, cached bool) *Index {
	t.Helper()
	idx := New("/src", "/other")
	var cache *indexcache.Cache
	if cached {
		store, err := sqlite.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		cache = indexcache.New(store)
	}
	for uri, text := range sources {
		if err := idx.Update(uri, []byte(text)); err != nil || idx.Partial(uri) {
			t.Fatalf("parse %s: %v %v", uri, err, idx.Problems(uri))
		}
		if cached {
			key := indexcache.For(Language(protocol.FilePath(uri)), sha256.Sum256([]byte(text)))
			idx.Save(uri, cache, key)
			cache.Flush()
			idx.Remove(uri)
			if !idx.Restore(uri, cache, key) {
				t.Fatal("cache miss", uri)
			}
		}
	}
	return idx
}

func TestCSharpDispatch(t *testing.T) {
	const contract = "file:///src/Contract.cs"
	const retailer = "file:///src/Retail.cs"
	const legacy = "file:///src/Legacy.cs"
	const extras = "file:///src/Extras.cs"
	const caller = "file:///src/Caller.cs"
	files := map[string]string{
		contract:                  "namespace Rates; public interface IRate { int Quote(int count); }",
		retailer:                  "using Rates; namespace Implementations; public class Retail : IRate { public int Quote(int n) => n * 2; }",
		legacy:                    "namespace Implementations; public class Legacy { public int Quote(int n) => n; public int Fee()=>1; }",
		extras:                    "using Implementations; using Rates; namespace Tools; public static class Extras { public static int Discount(this IRate x)=>2; public static int Discount(this Legacy x)=>3; }",
		caller:                    "using Rates; using Tools; using Implementations; class Caller { int C(IRate a, Retail b, Legacy c) => a.Quote(1)+b.Quote(2)+c.Quote(3)+a.Discount()+c.Discount()+c.Fee()+b.Discount(); }",
		"file:///other/Retail.cs": "namespace Implementations; public class Retail {public int Quote(int n)=>0;}",
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		for _, tc := range []struct{ call, uri, decl string }{
			{"a.Quote", contract, "Quote("},
			{"b.Quote", retailer, "Quote("},
			{"c.Quote", legacy, "Quote("},
			{"a.Discount", extras, "Discount(this IRate"},
			{"c.Discount", extras, "Discount(this Legacy"},
			{"b.Discount", extras, "Discount(this IRate"},
			{"c.Fee", legacy, "Fee()"},
		} {
			at := csAt(files[caller], tc.call)
			at.Character += 2
			got := idx.Definition(caller, at)
			if len(got) != 1 || got[0].URI != tc.uri || got[0].Range.Start != csAt(files[tc.uri], tc.decl) {
				t.Fatalf("cached=%v %s: %+v", cached, tc.call, got)
			}
		}
		at := csAt(files[contract], "Quote(")
		impl := idx.CSharpImplementations(t.Context(), contract, at)
		if len(impl) != 1 || impl[0].URI != retailer {
			t.Fatalf("implementation %+v", impl)
		}
		refs := idx.References(t.Context(), contract, at, false)
		if len(refs) != 2 || refs[0].Range.Start != csAt(files[caller], "Quote(1)") || refs[1].Range.Start != csAt(files[caller], "Quote(2)") {
			t.Fatalf("calls %+v", refs)
		}
		refs = idx.References(t.Context(), contract, at, true)
		if len(refs) != 4 {
			t.Fatalf("references %+v", refs)
		}
		read := func(uri string) (string, error) { return files[uri], nil }
		for _, loc := range refs {
			_, _, edits, err := idx.RenameSites(t.Context(), loc.URI, loc.Range.Start, "NewPrice", read)
			if err != nil || !slices.Equal(edits, refs) {
				t.Fatalf("rename from %v: %v, %v", loc, edits, err)
			}
		}
	}
}

func TestCSharpRejectUnsafeRename(t *testing.T) {
	const api = "file:///src/I.cs"
	const caller = "file:///src/Caller.cs"
	for _, extra := range []string{
		"class B: IA { public int Get(string i)=>1; }",
		"class B: IA { int IA.Get(int i)=>1; }",
		"class B { int Run(dynamic a)=>a.Get(1); }",
		"class B { int Run()=>Create().Get(1); }",
		"class B { int Run(IA a)=>a.After(1); }",
	} {
		files := map[string]string{api: "interface IA {int Get(int i);} class A:IA {public int Get(int x)=>x;}", caller: extra}
		idx := namespaceProject(t, files, false)
		read := func(uri string) (string, error) { return files[uri], nil }
		_, _, edits, err := idx.RenameSites(t.Context(), api, csAt(files[api], "Get("), "After", read)
		if err == nil || len(edits) > 0 {
			t.Fatalf("unsafe rename: %s %+v", extra, edits)
		}
	}
}

func TestCSharpLiteralDiagnostics(t *testing.T) {
	const helper = "file:///src/Helper.cs"
	const caller = "file:///src/App.cs"
	const src = `namespace Demo; class App { int Run(){ string x="😀"; var h = new Helper(); return h.Num("bad") + Helper.Scale("wrong") + h.Num(2) + Helper.Scale(7); }}`
	files := map[string]string{helper: "namespace Demo; class Helper {public int Num(int n)=>n; public static int Scale(int n)=>n;}", caller: src}
	idx := namespaceProject(t, files, true)
	items := idx.CSharpTypeProblems(t.Context(), caller)
	if len(items) != 2 || items[0].Code != "CS1503" || items[0].Range.Start != csAt(src, `"bad"`) || items[1].Range.Start != csAt(src, `"wrong"`) {
		t.Fatalf("%+v", items)
	}
	if err := idx.Update(helper, []byte("namespace Demo; class Helper {public int Num(object n)=>2; public static int Scale(int n)=>n; public static int Scale(string s)=>1;}")); err != nil {
		t.Fatal(err)
	}
	if got := idx.CSharpTypeProblems(t.Context(), caller); len(got) != 0 {
		t.Fatalf("stale or overloaded diagnostics %v", got)
	}
}

func TestCSharpCompletion(t *testing.T) {
	const caller = "file:///src/App.cs"
	files := map[string]string{
		"file:///src/Api.cs":   "namespace Api; public class Service { public void Fetch(){} private void Forget(){} public static void Find(){} } public class Other { public void FalsePositive(){} }",
		"file:///src/Tools.cs": "using Api; namespace Ext; public static class Tools { public static int Format(this Service s)=>1; public static int Format(this Other o)=>2; public static int Flatten(this Other o)=>3; }",
		caller:                 "using Api; using Ext; class Caller { int Run(Service svc)=>svc.F(); }",
	}
	idx := namespaceProject(t, files, false)
	for _, end := range []string{"svc.F", "svc.", "svc?.F"} {
		src := strings.Replace(files[caller], "svc.F", end, 1)
		if err := idx.Update(caller, []byte(src)); err != nil {
			t.Fatal(err)
		}
		items, ok := idx.completeCSharp(caller, src, renamePosition(src[:strings.Index(src, end)+len(end)]))
		if !ok || len(items) != 2 || items[0].Label != "Fetch" || items[1].Label != "Format" {
			t.Fatalf("end %s, completion %+v", end, items)
		}
	}
}

func TestCSharpExtensionVisibilityAndAmbiguity(t *testing.T) {
	const caller = "file:///src/App.cs"
	const ext = "file:///src/Extensions.cs"
	const call = "class User {int X(Service x)=>x.Get();}"
	body := "using Api; using A; " + call
	files := map[string]string{
		"file:///src/Api.cs": "namespace Api; public class Service {}",
		ext:                  "using Api; namespace A; public static class X {public static int Get(this Service x)=>1;}",
		"file:///src/B.cs":   "using Api; namespace B; public static class Y {public static int Get(this Service x)=>2;}",
		caller:               body,
	}
	idx := namespaceProject(t, files, false)
	if got := idx.Definition(caller, csAt(body, "Get")); len(got) != 1 || got[0].URI != ext {
		t.Fatal(got)
	}
	for _, uses := range []string{"using Api; ", "using Api; using A; using B; "} {
		src := uses + call
		if err := idx.Update(caller, []byte(src)); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(caller, csAt(src, "Get")); len(got) > 0 {
			t.Fatalf("%s resolved to %+v", uses, got)
		}
	}
}

func TestCSharpCompletionPaths(t *testing.T) {
	const caller = "file:///src/Use.cs"
	const factory = "file:///src/Factory.cs"
	const head = "using Alias = Api.Outer.Entry; using Api; namespace App; partial class Use { "
	files := map[string]string{
		factory: "namespace Api; public static class Factory { public static Outer.Entry Create() => new(); }",
		"file:///src/Types.cs": `namespace Api;
            public class Outer {
                public class Entry {
                    public int Field;
                    public static int FactoryCount { get; }
                    private int Forgotten { get; }
                    public Value Next { get; }
                    public int Flag { get; }
                }
            }
            public class Value { public int Final { get; } }
            public static class Settings { public static int Format { get; } private static int Forgotten; }`,
		"file:///src/Parts.cs":   "namespace App; partial class Use { static Inner Create() => new(); class Inner {public int First { get; }} }",
		"file:///other/Types.cs": "namespace Api; class Outer { public class Entry { public int Foreign; } }",
	}
	for _, cached := range []bool{false, true} {
		for _, tc := range []struct{ body, want string }{
			{"int M(Alias item)=>item?.F;", "Field Flag"},
			{"void M(Alias item){ int Read(Value item){ return item.F; } }", "Final"},
			{"void M(Alias item){ int Read(Unknown item){ return item.F; } }", ""},
			{"int M(){ var item = new Alias(); return item.F; }", "Field Flag"},
			{"int M()=>Factory.Create().F;", "Field Flag"},
			{"int M()=>Factory.Create().Next.F;", "Final"},
			{"int M()=>Api.Settings.F;", "Format"},
			{"int M()=>Alias.F;", "FactoryCount"},
			{"int M(){ var entry=Create(); return entry.F; }", "First"},
			{"int M(Dictionary<string, Outer.Entry> entries){ var item=entries[Key()]; return item.F; }", "Field Flag"},
			{"int M(Unknown<string, Outer.Entry> entries){ var item=entries[Key()]; return item.F; }", ""},
			{"int M(Outer.Entry entry){ var item=entry.Next; return item.F; }", "Final"},
		} {
			code := head + tc.body + " }"
			files[caller] = code
			idx := namespaceProject(t, files, cached)
			at := renamePosition(code[:strings.LastIndex(code, ";")])
			check := func(want string) {
				t.Helper()
				var got []string
				for _, item := range idx.Complete(caller, code, at) {
					got = append(got, item.Label)
					if item.Label == "Flag" && item.Kind != 10 || item.Label == "Field" && item.Kind != 5 {
						t.Fatalf("wrong kind %+v", item)
					}
				}
				if strings.Join(got, " ") != want {
					t.Fatalf("cached %t %q got %v, want %q", cached, tc.body, got, want)
				}
			}
			check(tc.want)
			if tc.body == "int M()=>Factory.Create().F;" {
				// No caller update. A changed signature must be picked up even after restoring the index.
				if err := idx.Update(factory, []byte(strings.Replace(files[factory], "Outer.Entry", "Value", 1))); err != nil {
					t.Fatal(err)
				}
				check("Final")
				if err := idx.Update(factory, []byte("namespace Api; public static class Factory { public static Value Create()=>new(); public static Outer.Entry Create(int n)=>new(); }")); err != nil {
					t.Fatal(err)
				}
				check("")
			}
		}
	}
}

func TestCSharpNamedLiteralDiagnostics(t *testing.T) {
	const helper = "file:///src/Helper.cs"
	const caller = "file:///src/App.cs"
	const defs = `namespace Demo; class Helper {public static void Run(int n, string @class = "", bool debug = false){} }`
	const src = `namespace Demo; class App { void Run(bool flag) {
        Helper.Run(1);
        Helper.Run(debug: false, n: 1);
        Helper.Run(2, /* before */ @class: "ok", debug: flag);
        string x="😀"; Helper.Run(debug: /* here */ "bad", n: "wrong", @class: x);
        Helper.Run(2, @class: 34);
        Helper.Run(n: "skip", bad: 1);
        Helper.Run("skip", n: 1);
        Helper.Run(n:"skip", debug: true, debug: flag);
        Helper.Run(@class: false);
    }}`
	for _, restore := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{caller: src, helper: defs}, restore)
		got := idx.CSharpTypeProblems(t.Context(), caller)
		want := []string{`"bad"`, `"wrong"`, "34"}
		if len(got) != len(want) {
			t.Fatalf("restore=%v: %+v", restore, got)
		}
		for i, needle := range want {
			if got[i].Code != "CS1503" || got[i].Range.Start != csAt(src, needle) {
				t.Fatalf("want %s: %+v", needle, got)
			}
		}
		if err := idx.Update(helper, []byte(strings.Replace(defs, "bool debug", "bool trace", 1))); err != nil {
			t.Fatal(err)
		}
		if got := idx.CSharpTypeProblems(t.Context(), caller); len(got) != 1 || got[0].Range.Start != csAt(src, "34") {
			t.Fatalf("stale binding: %+v", got)
		}
	}
}

func TestCSharpEnclosingNamespaceAndMethodRecovery(t *testing.T) {
	const api = "file:///src/Lib.cs"
	const caller = "file:///src/App.cs"
	const defs = `namespace Api { public static partial class Mapper {
    public static void Run(int limit = 10) {}
    } }`
	const call = `class Program { void Check(){ Mapper.Run(limit: "bad"); }}`
	for _, code := range []string{"namespace Api.Checks.Examples; " + call, "namespace Api.Checks.Examples {" + call + "}"} {
		idx := namespaceProject(t, map[string]string{api: defs, caller: code}, true)
		check := func(want int) {
			t.Helper()
			items := idx.CSharpTypeProblems(t.Context(), caller)
			if len(items) != want {
				t.Fatalf("want %d: %+v", want, items)
			}
			if want == 1 {
				if items[0].Range.Start != csAt(code, `"bad"`) {
					t.Fatal(items)
				}
				if got := idx.Definition(caller, csAt(code, "Run")); len(got) != 1 || got[0].URI != api {
					t.Fatalf("definition: %+v", got)
				}
			}
		}
		check(1)
		for _, tc := range []struct {
			source string
			errors int
		}{
			{defs + " class Unrelated { void Broken() { int a = ; } }", 1},
			{strings.Replace(defs, "10", "", 1), 0},
		} {
			if err := idx.Update(api, []byte(tc.source)); err != nil || !idx.Partial(api) {
				t.Fatalf("expected partial parse: %v", err)
			}
			check(tc.errors)
		}
		if err := idx.Update(api, []byte(defs)); err != nil {
			t.Fatal(err)
		}
		check(1)
		if err := idx.Update("file:///src/Shadow.cs", []byte("namespace Api.Checks; class Mapper {}")); err != nil {
			t.Fatal(err)
		}
		check(0)
	}
	// A using declaration imports its named namespace only.
	idx := namespaceProject(t, map[string]string{api: defs, caller: "using Api.Checks; " + call}, true)
	if got := idx.CSharpTypeProblems(t.Context(), caller); len(got) != 0 {
		t.Fatalf("imported an enclosing namespace: %+v", got)
	}
}

func TestCSharpContextualAsyncInLocalFunction(t *testing.T) {
	const caller = "file:///src/Use.cs"
	const lib = "file:///src/Lib.cs"
	const use = `using Connection = Api.Outer.Connection;
namespace App;
class Caller {
    async Task Run(bool async) {
        using var db = new Connection();
        async Task Execute() {
            // if (async) is a comment
            var msg = $"📝 {async} {db}";
            if (async) { await Pause(); }
            Func<Task> action = async () => await Pause();
            Check(db.LastParameterCount);
            Check(db.LastParameterIndex);
            Check(db.LastP);
        }
        await Execute();
    }
    async Task Later() { await Pause(); }
}`
	files := map[string]string{
		caller: use,
		lib: `namespace Api; public partial class Outer {
              public class Connection {
                  public int LastParameterCount {get;}
                  public int LastParameterNames;
                  public string LastParameterValues {get;}
                  private int LastParameterIndex;
              }
           }`,
		"file:///src/Other.cs": "namespace Api; public partial class Outer { public class Other { public int LastParameterIndex; } }",
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		csExpect(t, idx, files, caller, "|async} {db}", caller, "async) {\n        using")
		csExpect(t, idx, files, caller, "|async) { await", caller, "async) {\n        using")
		csExpect(t, idx, files, caller, "|LastParameterCount);", lib, "LastParameterCount {")
		for _, neg := range []string{"LastParameterIndex);", "async Task Execute", "async ()", "async Task Later", "async) is a comment"} {
			csExpect(t, idx, files, caller, "|"+neg, "", "")
		}
		var labels []string
		at := renamePosition(use[:strings.Index(use, "db.LastP);")+len("db.LastP")])
		for _, item := range idx.Complete(caller, use, at) {
			labels = append(labels, item.Label)
		}
		if strings.Join(labels, " ") != "LastParameterCount LastParameterNames LastParameterValues" {
			t.Fatalf("cached %t completions %v", cached, labels)
		}
		// A genuine syntax error must stay visible.
		broken := strings.Replace(use, "Check(db.LastP);", "var invalid = ;", 1)
		if err := idx.Update(caller, []byte(broken)); err != nil || !idx.Partial(caller) || len(idx.Problems(caller)) == 0 {
			t.Fatalf("unreported syntax error: %v", err)
		}
	}
}
