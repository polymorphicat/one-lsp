package lexical

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCSharpTypeDefinition(t *testing.T) {
	const api = "file:///src/Api.cs"
	const caller = "file:///src/Caller.cs"
	const factory = "file:///src/Factory.cs"
	files := map[string]string{
		api:                    "namespace Api; public interface IShape {} public class Red : IShape {} public class Blue : IShape {} public class Box<T> {}",
		"file:///other/Api.cs": "namespace Api; public interface IShape {} public class Red {}",
		"file:///src/Other.cs": "namespace Other; public class Red {}",
		factory:                "using Alias = Api.Red; namespace Shop; public class Factory { public static Alias Make(int n)=>new Alias(); public static Api.Blue Make(string s)=>new Api.Blue(); public Alias Paint {get;set;} }",
		caller: `using Api; using Other; using Shop; using I = Api.IShape; using Palette = Api;
class Caller {
    class Nested {}
    Nested prop {get;set;}
    I field;
    void Run(I subject, dynamic d, Unknown u, Red ambiguous, Box<int> box, Factory shop) {
        I x = subject;
        var y = Factory.Make(1);
        var z = new Palette.Blue();
        var w = Factory.Make(true);
        var fromProperty = shop.Paint;
        field = x;
        prop = new Nested();
        var alias = y;
        var a = d + 1;
        var b = u;
    }
}`,
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		for _, tc := range []struct{ needle, uri, want string }{
			{"subject;", api, "IShape"}, {"subject, dynamic", api, "IShape"}, {"field =", api, "IShape"},
			{"x;", api, "IShape"}, {"Make(1)", api, "Red"}, {"y;", api, "Red"},
			{"z =", api, "Blue"}, {"w =", "", ""}, {"Make(true)", "", ""},
			{"fromProperty =", api, "Red"}, {"Paint;", api, "Red"}, {"prop =", caller, "Nested"},
			{"d + 1;", "", ""}, {"u;", "", ""}, {"ambiguous,", "", ""}, {"box,", api, "Box<"},
		} {
			got := idx.CSharpTypeDefinition(caller, csAt(files[caller], tc.needle), nil)
			if tc.uri == "" && len(got) == 0 {
				continue
			}
			if len(got) != 1 || got[0].URI != tc.uri || got[0].Range.Start != csAt(files[tc.uri], tc.want) {
				t.Errorf("cached=%v type of %q: got %+v, want %s %s", cached, tc.needle, got, tc.uri, tc.want)
			}
		}
		if err := idx.Update(factory, []byte("namespace Shop; public class Factory { public static Api.Blue Make(int n)=>new Api.Blue(); }")); err != nil {
			t.Fatal(err)
		}
		got := idx.CSharpTypeDefinition(caller, csAt(files[caller], "y;"), nil)
		if len(got) != 1 || got[0].Range.Start != csAt(files[api], "Blue") {
			t.Errorf("stale inferred type %+v", got)
		}
	}
}

func TestCSharpDirectedImplementations(t *testing.T) {
	const api = "file:///src/Api.cs"
	const records = "file:///src/Records.cs"
	const call = "file:///src/Call.cs"
	files := map[string]string{
		api: `namespace Api;
public interface IShape { int Paint(int n); int Paint(string s); }
public interface IChild : IShape {}
public interface IUnused { int Paint(int n); }`,
		records: `using Shape = Api.IShape;
using A = Api;
namespace Items;
class Red : Shape {
    public int Paint(int x)=>x;
    public int Paint(string x)=>1;
}
abstract class Parent : A.IChild {
    public abstract int Paint(int y);
    public int Paint(string y)=>2;
}
class Blue : Parent { public override int Paint(int z)=>z; }
class Inherited : Blue {}
class Base {
    public int Paint(int a)=>a;
    public int Paint(string a)=>3;
}
class Child : Base, Shape {}
class Explicit : Shape {
    int Shape.Paint(int b)=>b;
    public int Paint(int unused)=>4;
    public int Paint(string b)=>5;
}
class Unrelated { public int Paint(int r)=>r; }
class Hidden : Blue { public new int Paint(int h)=>h; }`,
		call:                       `using Api; using Items; class Caller { int Run(IShape p, Red r)=>p.Paint(1)+p.Paint("a")+r.Paint(2)+p.Paint(true); }`,
		"file:///src/Other.cs":     "namespace Other; interface IShape {} class Red : IShape { public int Paint(int t)=>0; }",
		"file:///other/Foreign.cs": "class Foreign : Api.IShape { public int Paint(int n)=>n; }",
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		check := func(uri, needle string, want ...string) {
			t.Helper()
			got := idx.CSharpImplementations(t.Context(), uri, csAt(files[uri], needle))
			remaining := map[protocol.Position]bool{}
			for _, name := range want {
				remaining[csAt(files[records], name)] = true
			}
			for _, loc := range got {
				if loc.URI != records || !remaining[loc.Range.Start] {
					t.Errorf("cached=%v %s unexpected target %+v", cached, needle, loc)
				}
				delete(remaining, loc.Range.Start)
			}
			if len(remaining) > 0 {
				t.Errorf("cached=%v %s missing %v, got %+v", cached, needle, remaining, got)
			}
		}
		check(api, "IShape", "Red :", "Blue :", "Inherited :", "Child :", "Explicit :", "Hidden :")
		check(api, "IUnused")
		check(records, "Parent :", "Blue :", "Inherited :", "Hidden :")
		check(call, "IShape p", "Red :", "Blue :", "Inherited :", "Child :", "Explicit :", "Hidden :")
		check(api, "Paint(int n)", "Paint(int x)", "Paint(int z)", "Paint(int a)", "Paint(int b)")
		check(call, "Paint(1)", "Paint(int x)", "Paint(int z)", "Paint(int a)", "Paint(int b)")
		check(call, "Paint(\"a\")", "Paint(string x)", "Paint(string y)", "Paint(string a)", "Paint(string b)")
		check(call, "Paint(2)")
		check(call, "Paint(true)")
		check(records, "Paint(int y)", "Paint(int z)")
		check(records, "Paint(int z)")
	}
}

func TestCSharpImplementationRequiresResolvedSignature(t *testing.T) {
	const api = "file:///src/Api.cs"
	const impl = "file:///src/Impl.cs"
	files := map[string]string{
		api: "namespace Api; public class Color {} public interface IShape { Color Paint(Color c); void Unknown(Missing m); }",
		impl: `using C = Api.Color;
            namespace Paint;
            public class Color {}
            public class Good : Api.IShape {
                public C Paint(C good)=>good;
                public C Paint(Color other)=>new C();
                public void Unknown(Missing m) {}
            }
            public class WrongResult : Api.IShape { public Color Paint(C x)=>new Color(); }
            public class WrongArgument : Api.IShape { public C Paint(Color x)=>new C(); }
            public class Static : Api.IShape { public static C Paint(C x)=>x; }
            public class Private : Api.IShape { C Paint(C x)=>x; }`,
		"file:///src/Duplicate.cs": "namespace Other; public interface IShape { Api.Color Paint(Api.Color c); }",
		"file:///src/Ambiguous.cs": "using Api; using Other; public class Ambiguous : IShape { public Color Paint(Color c)=>c; }",
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		got := idx.CSharpImplementations(t.Context(), api, csAt(files[api], "Paint("))
		if len(got) != 1 || got[0].URI != impl || got[0].Range.Start != csAt(files[impl], "Paint(C good)") {
			t.Errorf("cached=%v resolved implementations %+v", cached, got)
		}
		if got := idx.CSharpImplementations(t.Context(), api, csAt(files[api], "Unknown(")); len(got) != 0 {
			t.Errorf("cached=%v unresolved parameter %+v", cached, got)
		}
	}
}
