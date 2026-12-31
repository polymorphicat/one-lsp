package golang

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestChainCompletionEdits(t *testing.T) {
	const src = `package app
type Handle interface { Header() map[string]string }
type Box[T any] struct { Value T; Handle }
func (b *Box[T]) Unwrap() T { return b.Value }
func use(b *Box[Handle]) { _ = "😀"; _ = b.Header()["name"] }
`
	idx, uri := example(t, map[string]string{"app.go": src})
	wantRange := protocol.Range{Start: mark(t, src, "b.|Header"), End: mark(t, src, "b.Header|")}
	items := idx.Complete(uri("app.go"), src, mark(t, src, "b.He|ader"))
	if len(items) != 3 || items[0].Label != "Header" || items[1].Label != "Unwrap().Header" || items[2].Label != "Value.Header" {
		t.Fatalf("expected direct and both indirect methods, got %+v", items)
	}
	for i, item := range items {
		if i > 0 && (item.FilterText != "Header" || item.SortText <= items[0].SortText) {
			t.Errorf("expected a lower-ranked match on Header: %+v", item)
		}
		if item.Kind != 2 || item.TextEdit == nil || item.TextEdit.Range != wantRange {
			t.Fatalf("bad method edit %+v", item)
		}
		start, _ := protocol.Offset(src, item.TextEdit.Range.Start)
		end, _ := protocol.Offset(src, item.TextEdit.Range.End)
		if edited := src[:start] + item.TextEdit.NewText + src[end:]; edited != strings.Replace(src, "b.Header", "b."+item.Label, 1) {
			t.Errorf("wrong insertion: %s", edited)
		}
	}
}

func TestChainCompletionSelection(t *testing.T) {
	const lib = `package model
type Detail struct { Field string; hidden string; Next *Detail }
func (d *Detail) Change() {}
func (d Detail) Check(int) {}
func (d Detail) Join(int, int) {}
func (d Detail) JoinAll(...int) {}
type Left struct { Conflict Detail; Name string }
type Right struct { Conflict Detail; Name string }
type Ambiguous struct { Left; Right }
type Model struct { Ambiguous; Data Detail; ptr *Detail; Nested Ambiguous }
func (Model) Value() Detail { return Detail{} }
func (Model) Pointer() *Detail { return nil }
func (Model) hidden() Detail { return Detail{} }
func (Model) Lookup(int) Detail { return Detail{} }
func (Model) Try() (Detail, error) { panic("") }
func (Model) Nothing() {}
`
	const src = `package app
import "example.org/model"
func pair() (int, int) { return 0, 0 }
func use(m model.Model, index map[int]model.Model) { _ = EXPR }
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
		{"m.Fi|", []string{"Data.Field", "Pointer().Field", "Value().Field"}},
		{"m.Ch|()", []string{"Data.Change", "Pointer().Change"}},
		{"index[0].Ch|()", []string{"Pointer().Change"}},
		{"m.Ch|(1)", []string{"Data.Check", "Pointer().Check", "Value().Check"}},
		{"m.Jo|(pair())", []string{"Data.Join", "Data.JoinAll", "Pointer().Join", "Pointer().JoinAll", "Value().Join", "Value().JoinAll"}},
		{"m.Jo|([]int{}...)", []string{"Data.JoinAll", "Pointer().JoinAll", "Value().JoinAll"}},
		{"m.Fi|()", nil},
		{"m.Na|", nil},
		{"m.hi|", nil},
		{"m.ie|", nil},
		{"m.F|", nil},
		{"model.Model.Fi|", nil},
		{"unknown.Fi|", nil},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			text := strings.Replace(src, "EXPR", strings.Replace(tc.expr, "|", "", 1), 1)
			items := idx.Complete(uri("app/app.go"), text, mark(t, text, tc.expr))
			var got []string
			for _, item := range items {
				if strings.Contains(item.Label, ".") {
					got = append(got, item.Label)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestChainCompletionLimits(t *testing.T) {
	var fields strings.Builder
	for i := 0; i < maxChainMembers+1; i++ {
		fmt.Fprintf(&fields, "Value%d string\n", i)
	}
	src := "package app\ntype Wide struct {\n" + fields.String() + "Last string }\ntype Parent struct { WideField Wide; LastDirect string }\nfunc f(p Parent){ _ = p.Va; _ = p.La }"
	idx, uri := example(t, map[string]string{"app.go": src})
	if items := idx.Complete(uri("app.go"), src, mark(t, src, "p.Va|")); len(items) != maxChainResults {
		t.Errorf("unexpected result count %d", len(items))
	}
	if items := idx.Complete(uri("app.go"), src, mark(t, src, "p.La|")); len(items) != 1 || items[0].Label != "LastDirect" {
		t.Errorf("expected only direct members after search budget exhausted, got %v", items)
	}
}
