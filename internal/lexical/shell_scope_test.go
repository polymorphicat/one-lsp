package lexical

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestShellDefinitionOrder(t *testing.T) {
	const root = "file:///demo/"
	for _, tc := range []struct {
		name, text string
	}{
		{"later declaration", `echo "$§mode"; mode=late`},
		{"later function", `§run; run() { :; }`},
		{"delayed function body", `invoke() { §run; }; ¤run() { :; }; invoke`},
		{"before local", `¤mode=global; f() { echo "$§mode"; local mode=local; }`},
		{"local initializer", `¤mode=global; f() { local mode="$§mode"; }`},
		{"same name inside and outside", `mode=global; f() { local ¤mode="$mode"; echo "$§mode"; }`},
		{"branch write", `f() { local ¤mode; if ok; then §mode=next; fi; }`},
		{"global write", `¤mode=init; f() { §mode=next; }`},
		{"loop initializer", `for mode in "$§mode"; do :; done`},
		{"same scope write", `f() { local ¤mode; mode=next; echo "$§mode"; }`},
		{"assignment reads old value", `¤mode=safe; mode="$§mode/two"`},
		{"function variable namespace", `run() { :; }; ¤run=yes; echo "$§run"`},
		{"unset variable", `mode=yes; unset mode; echo "$§mode"`},
		{"unset function", `run() { :; }; unset -f run; §run`},
		{"quoted literal", `mode=1; printf "(( §mode ))"`},
		{"real arithmetic", `¤mode=1; printf "$(( §mode ))"`},
		{"subshell", `( mode=hidden ); echo "$§mode"`},
		{"command substitution", `tmp=$(mode=hidden; echo "$mode"); echo "$§mode"`},
		{"nested function", `build() { run() { :; }; }; §run`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := New("/demo")
			src := strings.NewReplacer("§", "", "¤", "").Replace(tc.text)
			if err := idx.Update(root+"run.sh", []byte(src)); err != nil {
				t.Fatal(err)
			}
			position := func(mark string) protocol.Position {
				part, _, _ := strings.Cut(tc.text, mark)
				return renamePosition(strings.NewReplacer("§", "", "¤", "").Replace(part))
			}
			hits := idx.Definition(root+"run.sh", position("§"))
			if !strings.Contains(tc.text, "¤") {
				if len(hits) > 0 {
					t.Fatalf("unexpected jump %+v", hits)
				}
				return
			}
			if len(hits) != 1 || hits[0].Range.Start != position("¤") {
				t.Fatalf("want %+v, got %+v", position("¤"), hits)
			}
		})
	}
}

func TestShellSourceVisibility(t *testing.T) {
	const root = "file:///demo/"
	idx := New("/demo")
	for name, text := range map[string]string{
		"a.sh":     "render() { :; }\ncolor=blue",
		"b.sh":     "render() { :; }\ncolor=yellow",
		"chain.sh": "load() { source ./b.sh; }\nsource ./a.sh",
		"other.sh": "render() { :; }\ncolor=green",
	} {
		if err := idx.Update(root+name, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ code, want string }{
		{`§render; . ./a.sh`, ""},
		{`. ./a.sh; §render; . ./b.sh`, "a.sh"},
		{`. ./a.sh; . ./b.sh; §render`, "b.sh"},
		{`. ./a.sh; . ./b.sh; . ./a.sh; §render`, "a.sh"},
		{`. ./a.sh; . ./b.sh; . "$plugin"; §render`, ""},
		{`. ./a.sh; . ./b.sh; echo "$§color"`, ""},
		{`. ./a.sh; echo "$§color"; . ./b.sh`, "a.sh"},
		{`f() { . ./a.sh; §render; }; g() { . ./b.sh; render; }`, "a.sh"},
		{`f() { . ./a.sh; }; §render`, ""},
		{`f() { . ./a.sh; }; g() { §render; }`, ""},
		{`( . ./a.sh; §render )`, "a.sh"},
		{`( . ./a.sh ); §render`, ""},
		{`if ok; then . ./a.sh; §render; fi`, "a.sh"},
		{`if ok; then . ./a.sh; else §render; fi`, ""},
		{`if ok; then . ./a.sh; fi; §render`, ""},
		{`source ./a.sh & §render`, ""},
		{`false && source ./a.sh; §render`, ""},
		{`source ./a.sh && §render`, "a.sh"},
		{`. ./a.sh; . "$plugin"; §render`, ""},
		{`. ./a.sh; . "$plugin"; . ./b.sh; §render`, "b.sh"},
		{`render() { :; }; . ./a.sh; §render`, "a.sh"},
		{`. ./a.sh; render() { :; }; §render`, "run.sh"},
		{`render() { :; }; . ./missing.sh; §render`, "run.sh"},
		{`source ./chain.sh; §render`, "a.sh"},
		{`source ./a.sh; f() { echo "$§color"; local color; }`, "a.sh"},
		{`source ./a.sh; f() { local color="$§color"; }`, "a.sh"},
		{`source "$root/a.sh"; §render`, ""},
		{`# shellcheck source=a.sh
source "$root/file.sh"; §render`, "a.sh"},
		{`# shellcheck source=a.sh
source ./b.sh; §render`, "b.sh"},
	} {
		before, after, _ := strings.Cut(tc.code, "§")
		if err := idx.Update(root+"run.sh", []byte(before+after)); err != nil {
			t.Fatal(err)
		}
		hits := idx.Definition(root+"run.sh", renamePosition(before))
		if tc.want == "" && len(hits) != 0 || tc.want != "" && (len(hits) != 1 || hits[0].URI != root+tc.want) {
			t.Errorf("%s: want %q, got %+v", tc.code, tc.want, hits)
		}
	}
}

func TestShellReferencesByVisibility(t *testing.T) {
	const root = "file:///demo/"
	idx := New("/demo")
	for name, text := range map[string]string{
		"a.sh":   "render() { :; }",
		"b.sh":   "render() { :; }",
		"run.sh": "render\n. ./a.sh\nrender\n. ./b.sh\nrender\n",
	} {
		if err := idx.Update(root+name, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	got := idx.References(context.Background(), root+"a.sh", protocol.Position{}, false)
	if len(got) != 1 || got[0].Range.Start.Line != 2 {
		t.Fatalf("wrong calls for the first import: %+v", got)
	}
	for _, tc := range []struct{ code, want string }{
		{"ren§; source ./a.sh", ""},
		{"source ./a.sh; ren§", "render"},
		{"source ./a.sh; . ./b.sh; ren§", "render"},
		{"source ./a.sh; . ./b.sh; . \"$plugin\"; ren§", ""},
		{"source ./a.sh; unset -f render; ren§", ""},
		{`source ./a.sh; . "$plugin"; ren§`, ""},
		{"f() { source ./a.sh; }; ren§", ""},
		{"f() { source ./a.sh; ren§; }", "render"},
		{"echo $mo§; mode=late", ""},
		{"f() { echo $mo§; local mode=late; }", ""},
		{"f() { ren§; }; render() { :; }", "render"},
	} {
		before, after, _ := strings.Cut(tc.code, "§")
		var labels []string
		for _, item := range idx.Complete(root+"run.sh", before+after, renamePosition(before)) {
			labels = append(labels, item.Label)
		}
		if !slices.Equal(labels, strings.Fields(tc.want)) {
			t.Errorf("%s: want %s, got %v", tc.code, tc.want, labels)
		}
	}
}

func TestShellQuotedArithmeticWord(t *testing.T) {
	const uri = "file:///demo/helpers.bash"
	const src = `join() {
  if eval "(( \${#${array}[@]} > 0 ))"; then
    echo ok
  fi
}
render() { :; }
`
	idx := New("/demo")
	if err := idx.Update(uri, []byte(src)); err != nil {
		t.Fatal(err)
	}
	if idx.Partial(uri) || len(idx.Problems(uri)) > 0 {
		t.Fatalf("quoted text swallowed following code: %v", idx.Problems(uri))
	}
	if err := idx.Update("file:///demo/run.sh", []byte(". ./helpers.bash\nrender")); err != nil {
		t.Fatal(err)
	}
	hits := idx.Definition("file:///demo/run.sh", protocol.Position{Line: 1})
	if len(hits) != 1 || hits[0].URI != uri || hits[0].Range.Start.Line != 5 {
		t.Fatalf("missing declaration after quoted word: %+v", hits)
	}
	if err := idx.Update(uri, []byte(src+"if test 1; then\n")); err != nil {
		t.Fatal(err)
	}
	if !idx.Partial(uri) || len(idx.Problems(uri)) == 0 {
		t.Fatal("masked a genuine syntax error")
	}
}
