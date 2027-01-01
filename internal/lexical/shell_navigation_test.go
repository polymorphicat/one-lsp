package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestShellSourceOrderAndBarriers(t *testing.T) {
	const caller = "file:///src/caller.sh"
	const dir = "file:///src/"
	idx := namespaceProject(t, map[string]string{
		dir + "base.sh":    "draw() { :; }",
		dir + "over.sh":    "draw() { :; }",
		dir + "after.sh":   "draw() { :; }\n. ./over.sh",
		dir + "before.sh":  ". ./over.sh\ndraw() { :; }",
		dir + "loop.sh":    ". ./loop.sh",
		dir + "remove.sh":  "unset -f draw",
		dir + "dynamic.sh": ". \"$plugin\"",
	}, true)
	for _, item := range []struct{ script, want string }{
		{". ./base.sh; . ./after.sh;", "over.sh"},
		{". ./base.sh; . ./before.sh;", "before.sh"},
		{". ./base.sh; . ./over.sh; . ./base.sh;", "base.sh"},
		{". ./base.sh; . ./remove.sh;", ""},
		{". ./base.sh; . ./remove.sh; . ./over.sh;", "over.sh"},
		{". ./base.sh; . ./dynamic.sh;", ""},
		{". ./base.sh; . ./loop.sh;", ""},
		{". ./base.sh; unset -f draw; . ./over.sh;", "over.sh"},
		{"draw() { :; }; . ./base.sh; draw() { :; };", "caller.sh"},
	} {
		src := item.script + " draw"
		if err := idx.Update(caller, []byte(src)); err != nil {
			t.Fatal(err)
		}
		at := renamePosition(item.script + " ")
		for _, got := range [][]protocol.Location{idx.Definition(caller, at), idx.ShellImplementation(caller, at)} {
			if item.want == "" && len(got) != 0 || item.want != "" && (len(got) != 1 || got[0].URI != dir+item.want) {
				t.Errorf("%q: wanted %q, got %+v", item.script, item.want, got)
			}
		}
	}
}

func TestShellImplementationUsesTheVisibleFunction(t *testing.T) {
	const script = "file:///src/caller.sh"
	const first = "file:///src/a.sh"
	const second = "file:///src/b.sh"
	const src = `tone=red
tone before
source ./a.sh
tone first
source ./b.sh
tone second
echo "$tone"
unset -f tone
tone last`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{
			script: src, first: "tone() { :; }", second: "tone() { :; }",
			"file:///src/unrelated.sh": "tone() { :; }",
		}, cached)
		for _, tc := range []struct{ token, want string }{
			{"tone before", ""}, {"tone first", first}, {"tone second", second}, {"tone\"", ""}, {"tone last", ""},
		} {
			got := idx.ShellImplementation(script, renamePosition(src[:strings.Index(src, tc.token)]))
			if tc.want == "" {
				if len(got) > 0 {
					t.Errorf("cached=%t %s unwanted %+v", cached, tc.token, got)
				}
				continue
			}
			if len(got) != 1 || got[0].URI != tc.want {
				t.Errorf("cached=%t %s want %s got %+v", cached, tc.token, tc.want, got)
			}
		}
	}
}
