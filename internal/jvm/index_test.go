package jvm

import (
	"strings"
	"testing"
	"unicode/utf16"
)

const userURI = "file:///src/User.kt"
const serviceURI = "file:///src/Service.java"
const user = `package model

import api.Service as J

data class User(val name: String, var age: Int) {
    fun greet(service: J): String {
        val local = J()
        return service.title + local.message(this) + J.version()
    }
    companion object {
        @JvmStatic fun empty(): User = User("", 0)
    }
}

fun newUser(name: String): User = User(name, 0)
`
const service = `package api;
import model.User;
import model.UserKt;
public class Service {
    private String title;
    public String getTitle() { return title; }
    public String message(User who) {
        var u = new User("👩", 1);
        u.setAge(2);
        return "😀" + who.getName() + u.greet(this) + UserKt.newUser("x").getName()
            + User.empty().getName() + new User("A", 1).getAge();
    }
    public String message() { return ""; }
    public static String version() { return "v1"; }
}
`

func pos(t *testing.T, src, mark string) Position {
	t.Helper()
	start, end, ok := strings.Cut(mark, "|")
	i := strings.Index(src, start+end)
	if !ok || i < 0 {
		t.Fatalf("bad marker %q", mark)
	}
	before := src[:i+len(start)]
	return Position{Line: uint32(strings.Count(before, "\n")), Character: uint32(len(utf16.Encode([]rune(before[strings.LastIndexByte(before, '\n')+1:]))))}
}
func workspace(t *testing.T, files map[string]string) *Index {
	t.Helper()
	idx := New()
	for uri, src := range files {
		if err := idx.Update(uri, []byte(src)); err != nil {
			t.Fatal(err)
		}
	}
	return idx
}
func TestInterop(t *testing.T) {
	files := map[string]string{userURI: user, serviceURI: service, "file:///Other.java": "package other; class Service { String getTitle(){return null;} }"}
	idx := workspace(t, files)
	for _, tc := range []struct{ from, mark, to, dest string }{
		{serviceURI, "import model.|User;", userURI, "class |User"},
		{serviceURI, "new |User(", userURI, "class |User"},
		{serviceURI, "who.|getName()", userURI, "val |name"},
		{serviceURI, "u.|setAge(", userURI, "var |age"},
		{serviceURI, "u.|greet(", userURI, "fun |greet"},
		{serviceURI, "UserKt.|newUser(", userURI, "fun |newUser"},
		{serviceURI, "(\"x\").|getName", userURI, "val |name"},
		{serviceURI, "User.|empty(", userURI, "fun |empty"},
		{serviceURI, "empty().|getName", userURI, "val |name"},
		{serviceURI, "1).|getAge", userURI, "var |age"},
		{userURI, "api.|Service", serviceURI, "class |Service"},
		{userURI, "service: |J", serviceURI, "class |Service"},
		{userURI, "service.|title", serviceURI, "String |getTitle"},
		{userURI, "local.|message", serviceURI, "String |message(User"},
		{userURI, "J.|version", serviceURI, "String |version"},
	} {
		t.Run(tc.mark, func(t *testing.T) {
			got := idx.Definition(tc.from, pos(t, files[tc.from], tc.mark))
			want := pos(t, files[tc.to], tc.dest)
			if len(got) != 1 || got[0].URI != tc.to || got[0].Range.Start != want {
				t.Fatalf("got %+v want %s %+v", got, tc.to, want)
			}
		})
	}
	if got := idx.References(userURI, pos(t, user, "val |name"), false); len(got) != 3 {
		t.Errorf("references: %+v", got)
	}
	if got := idx.References(serviceURI, pos(t, service, "String |message()"), true); len(got) != 1 {
		t.Errorf("overload: %+v", got)
	}
}

func TestCompletion(t *testing.T) {
	for _, tc := range []struct{ uri, src, mark, label string }{
		{userURI, user, "service.|title", "title"},
		{userURI, user, "local.m|essage", "message"},
		{serviceURI, service, "who.|getName", "getName"},
		{serviceURI, service, "u.|greet", "greet"},
	} {
		idx := workspace(t, map[string]string{userURI: user, serviceURI: service})
		items := idx.Complete(tc.uri, tc.src, pos(t, tc.src, tc.mark))
		found := false
		for _, item := range items {
			if item.Label == tc.label {
				found = true
			}
		}
		if !found {
			t.Errorf("missing %s in %v", tc.label, items)
		}
	}
}
