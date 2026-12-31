package lexical

import (
	"slices"
	"strings"
	"testing"
)

func TestShellExpansionContext(t *testing.T) {
	const uri = "file:///demo/run.bash"
	idx := New("/demo")
	for _, tt := range []struct {
		src  string
		want []string
	}{
		{`printf '%s' $path/"$file" ${name} $* ${1}`, []string{"$path", "${name}", "$*", "${1}"}},
		{`[[ -f $path ]] && [ -x $target ] && test -e $input`, []string{"$target", "$input"}},
		{`var=$x cmd "$q" "$(echo $value)" > $result`, []string{"$value", "$result"}},
		{`echo "$x" '$y' \$z "$@" $@ $? $! $$ $# $RANDOM ${#q} $(( $x + 1 ))`, nil},
		{`echo ${arr[@]} ${arr[*]} ${prefix:-"$x"}`, nil},
		{`local a=$x; export b=$y; c=$z; (( $x + 1 )); case $x in y) :;; esac`, nil},
		{`cat <<EOF1
$path
EOF1
`, nil},
		{`a=123; b='safe'; c="simple"; d=$((2+1)); echo $a $b $c $d`, nil},
		{`a="one two"; b='*'; c="$1"; d=; echo $a $b $c $d`, []string{"$a", "$b", "$c", "$d"}},
		{`a=safe; a="$1"; echo $a; a=ok; echo $a`, []string{"$a"}},
		{`a=$1; if test -f x; then a=ok; fi; echo $a`, []string{"$a"}},
		{`var="a b"; f() { local var=yes; echo $var; }; echo $var`, []string{"$var"}},
		{`#!/bin/bash
# shellcheck disable=SC2086
echo $x
echo $y`, nil},
		{`true
# shellcheck disable=SC2154,SC2086
echo $x
echo $y`, []string{"$y"}},
	} {
		if err := idx.Update(uri, []byte(tt.src)); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(tt.src, "\n")
		var got []string
		for _, issue := range idx.Problems(uri) {
			if issue.Code != "SC2086" || issue.Severity != 3 || issue.Source != "one-lsp" {
				t.Fatalf("%s: %+v", tt.src, issue)
			}
			r := issue.Range
			got = append(got, lines[r.Start.Line][r.Start.Character:r.End.Character])
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %v want %v", tt.src, got, tt.want)
		}
	}
}

func TestShellExpansionBound(t *testing.T) {
	const uri = "file:///demo/run.sh"
	idx := New("/demo")
	if err := idx.Update(uri, []byte(strings.Repeat("echo $x\n", 200))); err != nil {
		t.Fatal(err)
	}
	if got := idx.Problems(uri); len(got) != 50 || got[49].Range.Start.Line != 49 {
		t.Fatalf("diagnostic budget: %d", len(got))
	}
	if err := idx.Update(uri, []byte("echo $x\nif true; then\n")); err != nil {
		t.Fatal(err)
	}
	if got := idx.Problems(uri); len(got) == 0 || got[0].Code != "syntax" {
		t.Fatalf("parser recovery: %v", got)
	}
	idx.Remove(uri)
	if used := idx.Usage("shellscript"); used.Bytes != 0 || used.Files != 0 {
		t.Fatalf("unreleased shell data: %v", used)
	}
}

func TestShellCompletion(t *testing.T) {
	const uri = "file:///work/bin/run.bash"
	idx := New("/work", "/outside")
	for path, text := range map[string]string{
		uri:                         "source ../old.sh\nlib_stale() { :; }",
		"file:///work/old.sh":       "lib_old() { :; }",
		"file:///work/lib/api.sh":   ". ./base.sh\nlib_hello() { local lib_secret; }\nlib_value=1",
		"file:///work/lib/base.sh":  "source ./api.sh\nlib_help() { :; }",
		"file:///outside/escape.sh": "lib_escape() { :; }",
	} {
		if err := idx.Update(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	const indirect = "# shellcheck source=lib/api.sh\nsource \"$BASEDIR/lib/api.sh\"\n"
	before := idx.DiskFile(uri)
	for _, tc := range []struct {
		code, want string
		kind       int
	}{
		{indirect + "if lib_he§; then :; fi", "lib_hello lib_help", 3},
		{indirect + "echo \"${lib_§}\"", "lib_value", 6},
		{"source ../lib/api.sh\nx=$(lib_§)", "lib_hello lib_help", 3},
		{"source \"$BASEDIR/lib/api.sh\"\nlib_§", "", 0},
		{"echo ok # shellcheck source=lib/api.sh\nsource \"$foo\"\nlib_§", "", 0},
		{"# shellcheck source=lib/api.sh\ntrue\nsource \"$foo\"\nlib_§", "", 0},
		{"# shellcheck source=../../outside/escape.sh\nsource \"$foo\"\nlib_§", "", 0},
		{"a() { local words; }; b() { local -a work world; echo \"${wor§[@]}\"; }", "work world", 6},
		{"for filename in \"$@\"; do echo \"😀 $fil§\"; done", "filename", 6},
		{"items[2]=hi; echo \"${it§}\"", "items", 6},
		{"display() { :; }; direction=hi; \"$di§\"", "direction", 6},
		{"result=1; echo \"$§\"", "result", 6},
		{"result=1; echo \"${§\"", "result", 6},
		{"result=1; echo \"${re§\"", "result", 6},
		{"result=1; echo '$re§'", "", 0},
		{"result=1; echo \\$re§", "", 0},
		{"result=1; # $re§", "", 0},
		{"export -f run; declare -p result; ready=1 true; echo $r§", "", 0},
	} {
		prefix, suffix, _ := strings.Cut(tc.code, "§")
		var labels []string
		for _, item := range idx.Complete(uri, prefix+suffix, renamePosition(prefix)) {
			labels = append(labels, item.Label)
			if item.Kind != tc.kind {
				t.Errorf("%s: wrong kind %v", tc.code, item)
			}
		}
		if !slices.Equal(labels, strings.Fields(tc.want)) || before != idx.DiskFile(uri) {
			t.Errorf("%s: got %q want %q without changing index", tc.code, labels, tc.want)
		}
	}
}
