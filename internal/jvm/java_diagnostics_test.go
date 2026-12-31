package jvm

import (
	"slices"
	"testing"
)

const javaGenericAPI = `package api;
public class Choices {
	public static <T> T pick(T a, T b) { return a; }
	public static <V, T> T select(V key, T a, T b) { return a; }
	public static <T> T empty() { return null; }
	public static <T> T echo(T a) { return a; }
	public static <T> T first(T... values) { return values[0]; }
	public static <T> T convert(T a, T b) { return a; }
	public static int convert(String a, String b) { return 0; }
}`

// Include the position so that an unrelated false positive cannot satisfy a test.
type javaProblem struct {
	code  string
	start Position
}

func checkJavaProblems(t *testing.T, idx *Index, src string, want ...javaProblem) {
	t.Helper()
	if err := idx.Update(serviceURI, []byte(src)); err != nil {
		t.Fatal(err)
	}
	if idx.Partial(serviceURI) {
		t.Fatal(idx.Problems(serviceURI))
	}
	var got []javaProblem
	items := idx.TypeProblems(t.Context(), serviceURI, []byte(src))
	for _, item := range items {
		got = append(got, javaProblem{item.Code, item.Range.Start})
	}
	if !slices.Equal(got, want) {
		t.Fatalf("want %v, got %+v", want, items)
	}
}

func TestJavaGenericResultDiagnostics(t *testing.T) {
	idx := workspace(t, map[string]string{"file:///api/Choices.java": javaGenericAPI})
	const src = `package app;
import api.Choices;
class Service {
	void text(String value) {}
	int fail(String label) {
		int bad = Choices.pick("one", /* or */ "two");
		var flag = Choices.select(1, true, false);
		text(flag);
		if (Choices.pick(1, 2)) {}
		text(Choices.echo(Choices.pick(1L, 2L)));
		String explicit = Choices.<Boolean>empty();
		String second = Choices.<String, Integer>select("id", 1, 2);
		Choices.<String, /* value */ Boolean>select("key", true, 7);
		return Choices.pick(label, ("suffix"));
	}
}`
	checkJavaProblems(t, idx, src,
		javaProblem{"jvm.assignment", pos(t, src, "bad = |Choices.pick")},
		javaProblem{"jvm.argument", pos(t, src, "text(|flag)")},
		javaProblem{"jvm.condition", pos(t, src, "if |(Choices.pick")},
		javaProblem{"jvm.argument", pos(t, src, "text(|Choices.echo")},
		javaProblem{"jvm.assignment", pos(t, src, "explicit = |Choices")},
		javaProblem{"jvm.assignment", pos(t, src, "second = |Choices")},
		javaProblem{"jvm.argument", pos(t, src, "true, |7")},
		javaProblem{"jvm.return", pos(t, src, "return |Choices")},
	)
}

func TestJavaGenericResultUncertain(t *testing.T) {
	idx := workspace(t, map[string]string{
		"file:///api/Choices.java":    javaGenericAPI,
		"file:///custom/Integer.java": "package custom; public class Integer {}",
	})
	const src = `package app;
import api.Choices;
class Service {
	void use(custom.Integer value, String text) {
		String good = Choices.pick("one", text);
		Object mixed = Choices.pick(1, "two");
		String missing = Choices.pick(1, unknown());
		String nullable = Choices.pick(null, null);
		String target = Choices.empty();
		Object wide = Choices.<Object>pick(1, 2);
		Integer boxed = Choices.<Integer>pick(null, 2);
		Choices.<String, Boolean>select("key", true, false);
		String varargs = Choices.first(values);
		int exact = Choices.convert("a", "b");
		String unresolvedOverload = Choices.convert(1, 2);
		long promoted = Choices.pick(1, 2);
		String other = Choices.<custom.Integer>empty();
		String unknownType = Choices.pick(value, value);
		String mixedUnknown = Choices.pick(1, false);
	}
}`
	checkJavaProblems(t, idx, src)
}

func TestJavaGenericReceiverDiagnostics(t *testing.T) {
	const source = `package api; public interface Source<T> { T get(); }`
	const pair = `package api; public interface Pair<K,V> extends Source<V> {}`
	const toggle = `package api;
	public abstract class Toggle implements Pair<Integer, Boolean> {}`
	const src = `package app;
import api.Source;
import api.Pair;
import api.Toggle;
class Service {
	void text(String value) {}
	void use(Source<String> labels, Pair<Boolean, String> pairs, Toggle toggle,
	         Source<? extends Boolean> upper, Source<?> unknown, Source raw,
	         Source<? super String> lower, Source<custom.Integer> custom) {
		int bad = labels.get();
		boolean flag = pairs.get();
		text(toggle.get());
		String name = upper.get();
		String ok = pairs.get();
		if (toggle.get()) {}
		int unresolved = unknown.get();
		boolean erased = raw.get();
		boolean contravariant = lower.get();
		String unsupported = custom.get();
	}
	<Boolean> void shadow(Source<Boolean> field) { String result = field.get(); }
}`
	idx := workspace(t, map[string]string{
		"file:///api/Source.java": source,
		"file:///api/Pair.java":   pair,
		"file:///api/Toggle.java": toggle,
	})
	checkJavaProblems(t, idx, src,
		javaProblem{"jvm.assignment", pos(t, src, "bad = |labels")},
		javaProblem{"jvm.assignment", pos(t, src, "flag = |pairs")},
		javaProblem{"jvm.argument", pos(t, src, "text(|toggle")},
		javaProblem{"jvm.assignment", pos(t, src, "name = |upper")},
	)
}

func TestJavaGenericScalarShadowing(t *testing.T) {
	idx := workspace(t, map[string]string{"file:///api/Choices.java": javaGenericAPI})
	const src = `package app;
import api.Choices;
class Service {
	static <Integer> Integer pick(Integer x, Integer y) { return x; }
	void use() {
		String good = pick("left", "right");
		String nested = pick(Choices.pick("one", "two"), "third");
	}
	<Integer> void witness() {
		String unknown = Choices.<Integer>empty();
	}
}`
	checkJavaProblems(t, idx, src)
}
