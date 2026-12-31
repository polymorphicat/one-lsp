package lexical

import (
	"strings"
	"testing"
)

func csExpect(t *testing.T, idx *Index, src map[string]string, from, use, to, decl string) {
	t.Helper()
	before, after, ok := strings.Cut(use, "|")
	if !ok || !strings.Contains(src[from], before+after) {
		t.Fatalf("invalid use %q", use)
	}
	at := csAt(src[from], before+after)
	at.Character += uint32(len(before))
	got := idx.Definition(from, at)
	if to == "" {
		if len(got) > 0 {
			t.Errorf("%q unexpectedly resolved to %+v", use, got)
		}
		return
	}
	if len(got) != 1 || got[0].URI != to || got[0].Range.Start != csAt(src[to], decl) {
		t.Errorf("%q resolved to %+v, want %s %s", use, got, to, decl)
	}
}

func TestCSharpOverloadCallsAreIndependent(t *testing.T) {
	const api = "file:///src/Api.cs"
	const caller = "file:///src/App.cs"
	const ambiguous = "file:///src/Ambiguous.cs"
	files := map[string]string{
		api: `namespace Api; public class Worker {
	public void Fit(int n) {}
	public void Fit(string s) {}
	public void Count(bool good, int n = 2) {}
	public void Count(string msg) {}
	public void Check() {}
	public void Check(int amount) {}
	public static void Start(int n) {}
	public class Nested {}
	public void Read() {}
	private void Hidden() {}
	public int Value;
	public static int Counter;
	public int Prop => 0;
}`,
		"file:///src/Other.cs": `namespace Other; public class Worker { public static void Stop() {} }`,
		ambiguous: `using Other; using Api; class Invalid {
	void Go() { Worker.Start(1); Worker.Stop(); var x=new Worker.Nested(); }
}`,
		caller: `using Api; using R = Api.Worker; namespace Test;
class Call {
	void Go(R w, Other.Worker other, dynamic x) {
		w.Fit(1); w.Fit("hi"); w.Fit(2);
		w.Count(good: true); w.Count(msg: "hi");
		w.Check(); w.Check(1); R.Start(1);
		w.Read(); w.Value=42; var y=w.Prop; var z=Worker.Counter;
		w.Fit(true); w.Fit(x); w.Check(1,2); w.Count(bad: "hi");
		other.Read(); Worker.Read(); w.Start(3); w.Hidden();
		w.Stop(); Worker.Prop.ToString(); var a=w.Counter;
		var bad = 0; var q = new Worker.Value();
	}
}`,
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		for _, tc := range []struct{ use, decl string }{
			{`w.|Fit(1)`, "Fit(int"}, {`w.|Fit("hi")`, "Fit(string"}, {`w.|Fit(2)`, "Fit(int"},
			{"w.|Count(good", "Count(bool"}, {"w.|Count(msg", "Count(string"},
			{"w.Count(|good:", "good,"}, {"w.Count(|msg:", "msg)"},
			{"w.|Check()", "Check()"}, {"w.|Check(1)", "Check(int"}, {"R.|Start", "Start(int"},
			{"w.|Read()", "Read()"}, {"w.|Value", "Value;"}, {"w.|Prop", "Prop =>"}, {"Worker.|Counter", "Counter;"},
		} {
			csExpect(t, idx, files, caller, tc.use, api, tc.decl)
		}
		for _, use := range []string{"w.|Fit(true)", "w.|Fit(x)", "w.|Check(1,2)", "w.|Count(bad:", "w.Count(|bad:", "other.|Read", "Worker.|Read", "w.|Start", "w.|Hidden", "w.|Stop", "Worker.|Prop", "w.|Counter", "new Worker.|Value"} {
			csExpect(t, idx, files, caller, use, "", "")
		}
		for _, use := range []string{"Worker.|Start", "Worker.|Stop", "new Worker.|Nested"} {
			csExpect(t, idx, files, ambiguous, use, "", "")
		}
		check := func(decl string, want ...string) {
			t.Helper()
			refs := idx.References(t.Context(), api, csAt(files[api], decl), false)
			if len(refs) != len(want) {
				t.Fatalf("cached=%v %s references %+v", cached, decl, refs)
			}
			for i, needle := range want {
				if refs[i].URI != caller || refs[i].Range.Start != csAt(files[caller], needle) {
					t.Fatalf("unexpected %s reference %+v", decl, refs[i])
				}
			}
		}
		check("Fit(int", "Fit(1)", "Fit(2)")
		check("Fit(string", `Fit("hi")`)
		read := func(uri string) (string, error) { return files[uri], nil }
		if _, _, edits, err := idx.RenameSites(t.Context(), caller, csAt(files[caller], "Fit(1)"), "NewFit", read); err == nil || len(edits) > 0 {
			t.Fatalf("unsafe rename of overloaded method: %v", edits)
		}
	}
}

func TestCSharpTypeAndValueSpaces(t *testing.T) {
	const types = "file:///src/Types.cs"
	const caller = "file:///src/Partial.cs"
	files := map[string]string{
		types: `namespace Api;
public static partial class Outer {
	public class Entry<T> { public T Value; }
	public class Entry { public int Count => 0; }
	public enum Status { Good, Bad }
}`,
		caller: `namespace Api;
public static partial class Outer {
	partial class Inner {
		Entry? field;
		Entry Entry => new Entry();
		Entry Make(Entry value) => new Entry();
		Entry<int> Other() => new Entry<int>();
		int Check() => Entry.Count;
		Status Current() => Status.Good;
		Status Missing() => Status.Unknown;
	}
}`,
		"file:///src/Decoy.cs": `namespace Api; class Entry {public int Count=>1;} class T {}`,
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		for _, use := range []string{"|Entry?", "|Entry Entry", "|Entry Make", "Make(|Entry value", "new |Entry()"} {
			csExpect(t, idx, files, caller, use, types, "Entry {")
		}
		csExpect(t, idx, files, caller, "|Entry<int> Other", types, "Entry<T>")
		csExpect(t, idx, files, caller, "new |Entry<int>", types, "Entry<T>")
		csExpect(t, idx, files, types, "public |T Value", types, "T>")
		csExpect(t, idx, files, caller, "=> |Entry.Count", caller, "Entry =>")
		csExpect(t, idx, files, caller, "Entry.|Count", types, "Count =>")
		csExpect(t, idx, files, caller, "=> |Status.Good", types, "Status {")
		csExpect(t, idx, files, caller, "Status.|Good", types, "Good,")
		csExpect(t, idx, files, caller, "Status.|Unknown", "", "")
	}
}

func TestCSharpReceiverPathUsesLiveDeclarations(t *testing.T) {
	const caller = "file:///src/App.cs"
	const factory = "file:///src/Factory.cs"
	const model = "file:///src/Model.cs"
	files := map[string]string{
		caller:  `using Api; class Use { void Run(){ var item=Factory.Make(); item.Read(); Factory.Make().Read(); } }`,
		factory: `namespace Api; public static class Factory {public static Entry Make()=>new();}`,
		model:   `namespace Api; public class Entry {public void Read(){}} public class Other {public void Read() {}}`,
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		change := func(to string) {
			t.Helper()
			if err := idx.Update(factory, []byte(strings.Replace(files[factory], "Entry", to, 1))); err != nil {
				t.Fatal(err)
			}
		}
		for _, tc := range []struct{ typ, decl string }{{"Entry", "Read(){}"}, {"Other", "Read() {}"}, {"Missing", ""}, {"Entry", "Read(){}"}} {
			change(tc.typ)
			dst := model
			if tc.decl == "" {
				dst = ""
			}
			csExpect(t, idx, files, caller, "item.|Read", dst, tc.decl)
			csExpect(t, idx, files, caller, "Make().|Read", dst, tc.decl)
			csExpect(t, idx, files, caller, "|var item", dst, tc.typ+" {")
		}
	}
}

func TestCSharpOverloadArgumentShapes(t *testing.T) {
	const api = "file:///src/Service.cs"
	const caller = "file:///src/Call.cs"
	files := map[string]string{
		api: `public static class Service {
	public static void Run(int n){}
	public static void Run(string text){}
	public static void Swap(int n){}
	public static void Swap(ref int n){}
	public static void Output(out int n){ n=1; }
	public static void Load<T>(int n){}
	public static void Load(int n){}
	public static void Fetch<T>(){}
}`,
		caller: `class Call { void Go(int n, string text) {
	Service.Run(n); Service.Run(text);
	Service.Swap(n); Service.Swap(ref n); Service.Swap(out n);
	Service.Output(out n); Service.Output(n);
	Service.Load(1); Service.Load<string>(1); Service.Load<int,string>(1);
	Service.Fetch(); Service.Fetch<bool>();
} }`,
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		for _, tc := range []struct{ use, decl string }{
			{"|Run(n)", "Run(int"}, {"|Run(text)", "Run(string"}, {"|Swap(n)", "Swap(int"},
			{"|Swap(ref n)", "Swap(ref"}, {"|Output(out n)", "Output(out"},
			{"|Load(1)", "Load(int"}, {"|Load<string>", "Load<T>"}, {"|Fetch<bool>", "Fetch<T>"},
		} {
			csExpect(t, idx, files, caller, tc.use, api, tc.decl)
		}
		for _, use := range []string{"|Swap(out n)", "|Output(n)", "|Load<int,string>", "|Fetch()"} {
			csExpect(t, idx, files, caller, use, "", "")
		}
	}
}

func TestCSharpReceiverGuards(t *testing.T) {
	const api = "file:///src/Api.cs"
	const caller = "file:///src/Use.cs"
	const extra = "file:///src/Extensions.cs"
	files := map[string]string{
		api: `namespace Api;
public class Base { public void Show() {} }
public class Child : Base {
	private class Hidden {}
	public int Code;
	public static Child New(int n) => new Child();
	public static Child New(string s) => new Child();
}
public static class Tools { public static int Number() => 4; }`,
		extra: `using Api; namespace Extras; public static class Extensions {
	public static void Show(this Child c) {}
	public static void Mark(this Child c, int value) {}
}`,
		caller: `using Api; using Extras; using static Api.Tools; class Use {
	static void Go(Child item) {
		item.Show(); item.Mark(1); item.Mark(); item.Mark(1,2);
		var n = Number();
		var value = Child.New(2).Code;
		var missing = Child.New().Code;
		var mismatch = Child.New(false).Code;
		var secret = new Child.Hidden();
	}
}`,
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		csExpect(t, idx, files, caller, "item.|Show", api, "Show()")
		csExpect(t, idx, files, caller, "item.|Mark(1)", extra, "Mark(this")
		csExpect(t, idx, files, caller, "|Number()", api, "Number()")
		csExpect(t, idx, files, caller, "New(2).|Code", api, "Code;")
		for _, use := range []string{"item.|Mark()", "item.|Mark(1,2)", "New().|Code", "New(false).|Code", "Child.|Hidden"} {
			csExpect(t, idx, files, caller, use, "", "")
		}
	}
}
