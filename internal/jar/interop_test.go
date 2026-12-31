package jar

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestLibrarySignatures(t *testing.T) {
	jar := os.Getenv("ONE_LSP_FIXTURE")
	if jar == "" {
		t.Skip("set ONE_LSP_FIXTURE to the compiled interop library")
	}
	c := New()
	if err := c.Add(jar); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(c.Parts("library"), "library.TextLibrary") {
		t.Fatal(c.Parts("library"))
	}
	box, _, err := c.Load("library.Box")
	if err != nil {
		t.Fatal(err)
	}
	if box.GenericSuffix != "<T extends java.lang.Number & java.lang.Comparable<T>>" ||
		!slices.ContainsFunc(box.Members, func(m Member) bool { return strings.Contains(m.Signature(), "java.util.List<? super T[]>") }) ||
		!slices.ContainsFunc(box.Members, func(m Member) bool {
			return strings.Contains(m.Signature(), "java.util.List<? super T> items, R[] prefix) throws java.io.IOException")
		}) {
		t.Error("generic signature lost")
	}
	if len(box.Constructors) == 0 || !strings.Contains(box.Constructors[0].Signature(), "Box(") {
		t.Error("missing constructor")
	}
	for name, want := range map[string]map[string]string{
		"library.TextLibrary": {
			"label":     "public fun kotlin.String.label(prefix: kotlin.String = …): kotlin.String?",
			"transform": "public fun <T : kotlin.CharSequence> transform(values: kotlin.collections.List<T?>, fallback: T? = …): kotlin.collections.Map<kotlin.String, T?>",
			"fetch":     "public suspend fun fetch(key: kotlin.String): kotlin.String?",
			"Labels":    "typealias Labels = kotlin.collections.List<kotlin.String?>",
		},
		"library.Record": {
			"title":  "public val title: T",
			"labels": "public var labels: kotlin.collections.List<T?>",
		},
	} {
		cls, _, err := c.Load(name)
		if err != nil || cls.Kotlin == nil {
			t.Fatalf("no metadata in %s: %v", name, err)
		}
		if name == "library.Record" && cls.Kotlin.Declaration != "public data class Record<T : kotlin.CharSequence>(title: T, labels: kotlin.collections.List<T?>)" {
			t.Error(cls.Kotlin.Declaration)
		}
		for _, m := range cls.Kotlin.Members {
			if m.Name == "transform" && m.JVMName != "transformValues" {
				t.Error("lost JVM name")
			}
			if sig, ok := want[m.Name]; ok && sig == m.Signature {
				delete(want, m.Name)
			}
		}
		if len(want) != 0 {
			t.Errorf("missing %v in %+v", want, cls.Kotlin)
		}
	}
}

// A minimal package proto for a nullable string result, including a compact
// string-table record. Exercise the decoder even without a Kotlin toolchain.
func TestKotlinMetadata(t *testing.T) {
	a := kotlinAnnotation{major: 2, kind: 2, d1: []string{"\x00\x04\x0a\x02\x08\x02\x1a\x08\x10\x00\x1a\x04\x30\x01\x18\x01"}, d2: []string{"greet", "kotlin/String"}}
	c := Class{Name: "sample.LibKt"}
	k := a.decode(c)
	if k == nil || len(k.Members) != 1 || k.Members[0].Signature != "public fun greet(): kotlin.String?" {
		t.Fatalf("%+v", k)
	}
	a.major = 99
	if a.decode(c) != nil {
		t.Fatal("unrecognized metadata should use the JVM view")
	}
	a.major = 2
	for _, bad := range []string{"", "\x00\xff", "\x00\x08\x01", "\x00\x00\x0a\xfe"} {
		a.d1 = []string{bad}
		if a.decode(c) != nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if got := modifiedUTF("abc\xc0\x80\xed\xa0\xbd\xed\xb8\x80"); got != "abc\x00😀" {
		t.Fatal(got)
	}
}

func TestGenericSignatures(t *testing.T) {
	m := Member{Name: "pick", Type: "java.lang.Object", Params: []string{"java.util.List", "int"}}
	m.memberSignature("<T:Ljava/lang/Object;>(Ljava/util/List<+TT;>;I)TT;")
	if m.Signature() != "public <T> T pick(java.util.List<? extends T> arg0, int arg1)" {
		t.Fatal(m.Signature())
	}
	f := Member{Name: "item", Type: "java.lang.Object"}
	f.memberSignature("Llib/Outer<TT;>.Inner<*>;")
	if f.Signature() != "public lib.Outer<T>.Inner<?> item" {
		t.Fatal(f.Signature())
	}
	for _, bad := range []string{"L", "[", "T", "Labc<TT;", "<>", "Llib/Outer<*>.Inner<"} {
		f := Member{Type: "int"}
		f.memberSignature(bad)
		if f.GenericType != "" {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestRelocatedKotlinPackageParts(t *testing.T) {
	// Module version 2.2.0, Kotlin package lib, JVM package impl.
	const header = "\x00\x00\x00\x03\x00\x00\x00\x02\x00\x00\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00"
	const part = "\x0a\x03lib\x12\x03Api\x2a\x03One\x2a\x03Two\x32\x01"
	for _, id := range []byte{0, 1} {
		c := New()
		c.module([]byte(header + "\x0a\x17" + part + string(id) + "\x1a\x04impl"))
		want := []string{"lib.Api"}
		if id == 0 {
			want = append(want, "impl.One", "impl.Two")
		}
		if !slices.Equal(c.Parts("lib"), want) || len(c.Parts("impl")) != 0 {
			t.Fatal(c.parts)
		}
	}
}
