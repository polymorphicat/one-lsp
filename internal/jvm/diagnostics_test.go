package jvm

import (
	"slices"
	"testing"
)

func TestScalarDiagnostics(t *testing.T) {
	for _, tt := range []struct {
		uri, text string
		want      []string
	}{
		{"Generic.java", `class Generic {
		    static <T> T echo(T input) {return input;}
		    static <T> T choose(T a, T b) {return a;}
		    int bad = echo("string");
		    String ok = echo("string");
		    Object good = choose(1, "other");
		}`, []string{"jvm.assignment"}},
		{"Named.kt", `fun configure(port: Int = 8080, name: String) {}
fun call() {
    configure(name = "ok")
    configure(name = "ok", port = 9090)
    configure(name = 17, port = 42)
    configure(port = 17)
    configure(name = "ok", name = "again")
}
`, []string{"jvm.argument", "jvm.namedArguments", "jvm.namedArguments"}},
		{"Generic.kt", `fun <T> echo(value: T): T = value
fun bad(): Int = echo(value = "wrong")
fun ok(): String = echo("ok")
`, []string{"jvm.return"}},
		{"Test.java", `class Test {
            int f(String name) {
                int x = "bad";
                boolean flag = 3;
                String y = name;
                long widened = 7;
                return name;
            }
            int overload(String s){return 1;}
            int overload(int n){return 1;}
            void ok(){overload("hey"); overload(5); unknown("bad");}
        }`, []string{"jvm.assignment", "jvm.assignment", "jvm.return"}},
		{"Test.kt", `fun a(x:Int): String = x
fun b(): String { return true }
fun allow(x:String?) {}
fun require(x:String) {}
fun ok() {
    val n: String = null
    val i: Int = "bad"
    val inferred = "str"
    a(inferred)
    allow(null)
    require(null)
    val maybe:String?=null
    val wide:Long=1
}
`, []string{"jvm.return", "jvm.return", "jvm.assignment", "jvm.assignment", "jvm.argument", "jvm.argument"}},
		{"Arity.java", `class Arity { void only(int n){} void f(){ only(); if ("bad") only(7); } }`, []string{"jvm.arity", "jvm.condition"}},
		{"Arity.kt", `fun only(n:Int) {}
fun g(){ only(2,3); if (42) only(7) }`, []string{"jvm.arity", "jvm.condition"}},
		{"Use.kt", `package demo
fun use() {
    val s: String = Api.take(42)
    Api.take("wrong")
}
`, []string{"jvm.assignment", "jvm.argument"}},
	} {
		t.Run(tt.uri, func(t *testing.T) {
			idx := New()
			if err := idx.Update("file:///Api.java", []byte("package demo; public class Api { public static int take(int i) {return i;} }")); err != nil {
				t.Fatal(err)
			}
			uri := "file:///" + tt.uri
			if err := idx.Update(uri, []byte(tt.text)); err != nil {
				t.Fatal(err)
			}
			if idx.Partial(uri) {
				t.Fatal(idx.Problems(uri))
			}
			var got []string
			list := idx.TypeProblems(t.Context(), uri, []byte(tt.text))
			for _, d := range list {
				got = append(got, d.Code)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("want %v, got %#v", tt.want, list)
			}
		})
	}
}
