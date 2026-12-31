package golang

import (
	"slices"
	"strings"
	"testing"
)

func TestCompleteStructLiteralKeys(t *testing.T) {
	const lib = `package model
type Embedded struct { ValuePromoted string }
type Box[T any] struct {
	Embedded
	Value T
	ValueTaken T
	valueHidden T
}
func (*Box[T]) ValueMethod() {}
`
	const src = `package app
import m "example.org/model"
var ValueLocal = "ok"
func run() {
	_ = "😀"
	_ = EXPR
}
`
	idx, uri := example(t, map[string]string{
		"go.mod":         "module example.org\ngo 1.23\n",
		"model/model.go": lib,
		"app/app.go":     src,
	})
	for _, tc := range []struct {
		expr string
		want []string
	}{
		{`&m.Box[string]{Val|ue: "", ValueTaken: ""}`, []string{"Value"}},
		{`[]*m.Box[string]{{ValueTaken: "", Val|}}`, []string{"Value"}},
		{`m.Box[string]{ValueTaken: "", |}`, []string{"Embedded", "Value"}},
		{`m.Box[string]{ValueTaken: "", value|: ""}`, nil},
		{`m.Box[string]{Val|}`, []string{"Value", "ValueLocal", "ValueTaken"}},
		{`m.Box[string]{Value: Val|}`, []string{"ValueLocal"}},
		{`m.Box[string]{m.Embedded{}, Val|}`, []string{"ValueLocal"}},
		{`map[string]int{Val|: 1}`, []string{"ValueLocal"}},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			text := strings.Replace(src, "EXPR", strings.Replace(tc.expr, "|", "", 1), 1)
			items := idx.Complete(uri("app/app.go"), text, mark(t, text, tc.expr))
			var got []string
			for _, item := range items {
				got = append(got, item.Label)
				if item.Label == "Value" && (item.Kind != 5 || !strings.Contains(item.Detail, "string")) {
					t.Errorf("expected an instantiated field, got %+v", item)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCompletionPrefersAssignableValues(t *testing.T) {
	const src = `package app
type endpoint struct { paramKeys []string; pattern string }
func pair(e endpoint) (first, second string) { return "", e.pa }
func nested(e endpoint) string { return e.pa.name }
func use(e endpoint) (string, bool) {
	var s string
	s = e.pa
	_ = func() (int, string) { return 0, e.pa }
	return e.pa, true
}
`
	idx, uri := example(t, map[string]string{"app.go": src})
	for _, needle := range []string{`return "", e.pa|`, "s = e.pa|", "return 0, e.pa|", "return e.pa|, true"} {
		items := idx.Complete(uri("app.go"), src, mark(t, src, needle))
		if len(items) != 2 || items[0].Label != "pattern" || items[1].Label != "paramKeys" || items[0].SortText >= items[1].SortText {
			t.Errorf("%s: %v", needle, items)
		}
	}
	items := idx.Complete(uri("app.go"), src, mark(t, src, "return e.pa|.name"))
	if len(items) != 2 || items[0].SortText != "" || items[1].SortText != "" {
		t.Errorf("inherited the return type on an intermediate receiver: %v", items)
	}
}

func TestCompleteOnlyCodeIdentifiers(t *testing.T) {
	const src = "package app\nconst InvoiceTotal=1\nvar p=Invoi\n"
	idx, uri := example(t, map[string]string{"app.go": src})
	for _, tc := range []struct {
		cursor string
		code   bool
	}{
		{"var p=Invoi|", true},
		{"var p=/* Invoi */Invoi|", true},
		{"// Invoi|", false},
		{"var p=1 // Invoi|", false},
		{"/* text\nInvoi| */", false},
		{`var p="Invoi|"`, false},
		{"var p=\x60raw\nInvoi|\x60", false},
		{"var p=\"Invoi|", false},
	} {
		t.Run(tc.cursor, func(t *testing.T) {
			text := strings.Replace(src, "var p=Invoi", strings.Replace(tc.cursor, "|", "", 1), 1)
			items := idx.Complete(uri("app.go"), text, mark(t, text, tc.cursor))
			if tc.code && (len(items) != 1 || items[0].Label != "InvoiceTotal") || !tc.code && len(items) != 0 {
				t.Errorf("completion in %q: %+v", tc.cursor, items)
			}
		})
	}
}
