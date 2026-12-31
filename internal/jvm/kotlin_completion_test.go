package jvm

import (
	"slices"
	"strings"
	"testing"
)

func TestKotlinCompletionCollections(t *testing.T) {
	const api = `package api
import model.Entry as Row
class Store {
    fun rows(): List<Row> = TODO()
    fun lookup(): Row? = TODO()
}
`
	const models = `package model
open class Named(val title: String?)
class Entry(val detail: Detail?) : Named("")
class Detail(val description: String)
`
	for _, tc := range []struct{ expr, want, absent string }{
		{"store.rows()[0].detail?.|", "description", "title"},
		{"store.rows().find { it.| }", "title", "description"},
		{"val rows = store.rows(); rows.map { entry -> entry.| }", "detail", "description"},
		{"val rows = store.rows(); val first = rows.first { it.title != null }; first.|", "detail", "description"},
		{"val row = store.lookup()?.apply { work() }; row?.|", "title", "description"},
		{"val row = row.also { work() }; row.|", "", "title"},
		{"store.rows().firstOrNull()?.|", "title", "description"},
		{"store.rows().first().detail?.let { it.| }", "description", "title"},
		{"store.rows().forEach { it.detail?.also { it.| } }", "description", "title"},
		{"requireNotNull(store.lookup()).|", "detail", "description"},
		{"checkNotNull(store.lookup()) { \"missing\" }.|", "title", "description"},
		{"val word = store.lookup()?.title; if (!word.isNull|()) work()", "isNullOrEmpty", "isNotEmpty"},
		{"store.lookup()?.title.isNull|", "isNullOrBlank", "isNotEmpty"},
		{"val map: Map<String, model.Detail> = TODO(); map[\"x\"]?.|", "description", "title"},
		{"store.rows().map { it.title }; it.|", "", "title"},
		{"val a: Set<model.Entry> = TODO(); a[0].|", "", "title"},
		{"val a: custom.List<model.Entry> = TODO(); a.first().|", "", "title"},
		{"val a = a; a.first().|", "", "title"},
		{"val a = store.rows(); a.unknown { it.| }", "", "title"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			const uri = "file:///use.kts"
			src := "import api.Store\nfun use(store: Store) { " + strings.Replace(tc.expr, "|", "x", 1) + " }"
			idx := workspace(t, map[string]string{uri: src, "file:///Store.kt": api, "file:///Entry.kt": models})
			mark := strings.Replace(tc.expr, "|", "|x", 1)
			items := idx.Complete(uri, src, pos(t, src, mark))
			has := func(name string) bool {
				return slices.ContainsFunc(items, func(c Completion) bool { return c.Label == name })
			}
			if tc.want != "" && !has(tc.want) || has(tc.absent) {
				t.Errorf("got %+v, want %q without %q", items, tc.want, tc.absent)
			}
		})
	}
}

func TestKotlinCompletionShadowing(t *testing.T) {
	const src = `class Item(val label: String)
class List<T>
class Other(val size: Int)
fun requireNotNull(value: Item): Other = TODO()
fun test(items: List<Item>, row: Item) {
    items[0].label
    requireNotNull(row).size
}
`
	idx := workspace(t, map[string]string{userURI: src})
	for _, mark := range []string{"items[0].|label", "requireNotNull(row).|size"} {
		got := idx.Complete(userURI, src, pos(t, src, mark))
		if slices.ContainsFunc(got, func(c Completion) bool { return c.Label == "label" }) {
			t.Errorf("ignored shadowing at %s: %+v", mark, got)
		}
		if strings.Contains(mark, "requireNotNull") && !slices.ContainsFunc(got, func(c Completion) bool { return c.Label == "size" }) {
			t.Errorf("lost the declared function at %s: %+v", mark, got)
		}
	}
}
