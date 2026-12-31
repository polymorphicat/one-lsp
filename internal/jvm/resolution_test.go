package jvm

import (
	"strings"
	"testing"
)

func TestScopeAndInheritance(t *testing.T) {
	const kt = `package example
import api.*
class Child : Parent() {
    fun test(arg: Service) {
        arg.run()
        val other = Child()
        other.inherited()
        // arg.run()
        val example = "arg.run()"
    }
    fun unrelated(arg: Unrelated) = arg.run()
}
`
	const java = `package api;
class Parent { void inherited() {} }
class Service { void run() {} }
class Unrelated { void run() {} }
`
	idx := workspace(t, map[string]string{userURI: kt, serviceURI: java})
	for _, tc := range []struct{ mark, dest string }{
		{"arg.|run()", "Service { void |run"},
		{"Unrelated) = arg.|run", "Unrelated { void |run"},
		{"other.|inherited", "void |inherited"},
	} {
		d := idx.Definition(userURI, pos(t, kt, tc.mark))
		if len(d) != 1 || d[0].URI != serviceURI || d[0].Range.Start != pos(t, java, tc.dest) {
			t.Errorf("%q resolved to %+v", tc.mark, d)
		}
	}
	refs := idx.References(serviceURI, pos(t, java, "Service { void |run"), false)
	if len(refs) != 1 {
		t.Errorf("unexpected references including shadowed names or comments: %+v", refs)
	}
}

func TestFacadeAndCalls(t *testing.T) {
	const kt = `@file:JvmName("Helpers")
package sample
fun calculate(n: Int): Int = n * 2
`
	const java = `package other;
import static sample.Helpers.calculate;
class Client { int call(){ return calculate(1) + calculate(2); } }
`
	idx := workspace(t, map[string]string{userURI: kt, serviceURI: java})
	items := idx.PrepareCalls(serviceURI, pos(t, java, "|calculate(1)"))
	if len(items) != 1 || items[0].URI != userURI {
		t.Fatalf("facade: %+v", items)
	}
	calls := idx.Calls(items[0], true)
	if len(calls) != 1 || calls[0].From.Name != "call" || len(calls[0].Ranges) != 2 {
		t.Fatalf("incoming: %+v", calls)
	}
	out := idx.Calls(*calls[0].From, false)
	if len(out) != 1 || *out[0].To != items[0] || len(out[0].Ranges) != 2 {
		t.Errorf("outgoing: %+v", out)
	}
}

func TestCompactKotlinClasses(t *testing.T) {
	const kt = `package models
class A { fun first() = "first" }
class B { fun second() = "second" }
`
	idx := workspace(t, map[string]string{userURI: kt})
	if symbols := idx.Symbols("", ""); len(symbols) != 4 {
		t.Errorf("missing compact declaration: %+v", symbols)
	}
}

func TestCompletionsWhileTyping(t *testing.T) {
	for _, tc := range []struct{ uri, src, label string }{
		{userURI, "package model\nimport api.Service\nfun run(s: Service) { s.| }", "message"},
		{serviceURI, "package api; import model.User; class A { void run(User u) { u.| } }", "getName"},
	} {
		idx := workspace(t, map[string]string{userURI: user, serviceURI: service})
		src := strings.Replace(tc.src, "|", "", 1)
		if err := idx.Update(tc.uri, []byte(src)); err != nil {
			t.Fatal(err)
		}
		items := idx.Complete(tc.uri, src, pos(t, src, tc.src))
		found := false
		for _, item := range items {
			if item.Label == tc.label {
				found = true
			}
		}
		if !found {
			t.Errorf("want %s, got %v", tc.label, items)
		}
	}
}

func TestMixedImplementations(t *testing.T) {
	const kt = "package demo\nclass KotlinJob : Job {\n override fun run() {}\n}\ninterface Task {\n fun start()\n}\n"
	const java = "package demo; interface Job { void run(); } class JavaTask implements Task { public void start() {} }"
	idx := workspace(t, map[string]string{userURI: kt, serviceURI: java})
	for _, tc := range []struct{ src, from, mark, to string }{
		{java, serviceURI, "interface |Job", userURI},
		{java, serviceURI, "void |run()", userURI},
		{kt, userURI, "interface |Task", serviceURI},
		{kt, userURI, "fun |start()", serviceURI},
	} {
		got := idx.Implementations(tc.from, pos(t, tc.src, tc.mark))
		if len(got) != 1 || got[0].URI != tc.to {
			t.Errorf("implementation of %s: %+v", tc.mark, got)
		}
	}
}
