package syntax

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Simulate the backwards seeks used by e.g. an external scanner. Check
// bounds on the bytes actually passed to the binding, independent of RSS.
func TestTreeInputRewinds(t *testing.T) {
	src := bytes.Repeat([]byte("界🙂\n"), 24000)
	in := treeInput{src: src, size: 4096}
	read := func(off int) []byte {
		b := in.read(off, ts.Point{})
		if len(b) == 0 || !bytes.Equal(b, src[off:off+len(b)]) || !utf8.Valid(b) {
			t.Fatalf("invalid window at %d length %d", off, len(b))
		}
		return b
	}
	first := read(0)
	second := read(len(first))
	if len(first) != 4096 || len(second) != 4096 {
		t.Fatal("sequential reads should keep large windows")
	}
	for i := 0; i < 8000; i++ {
		if n := len(read(i * 8)); n > 256+utf8.UTFMax-1 {
			t.Fatalf("rewind read %d bytes", n)
		}
	}
	for _, off := range []int{-1, len(src), len(src) + 1} {
		if len(in.read(off, ts.Point{})) != 0 {
			t.Fatal("read past the input")
		}
	}
}

func TestTreeInputUTF8AndMalformed(t *testing.T) {
	for _, extra := range []string{"🙂", "語", "é", strings.Repeat("\x80", 128)} {
		src := []byte(strings.Repeat("x", 4095) + extra + "z")
		in := treeInput{src: src, size: 4096}
		b := in.read(0, ts.Point{})
		if len(b) > 4099 || (utf8.Valid(src) && !utf8.Valid(b)) ||
			!bytes.Equal(append(bytes.Clone(b), in.read(len(b), ts.Point{})...), src) {
			t.Fatalf("split or overran a character after %d bytes", len(b))
		}
	}
}

func TestTreeInputParseSpans(t *testing.T) {
	p := ts.NewParser()
	defer p.Close()
	if err := p.SetLanguage(bashGrammar); err != nil {
		t.Fatal(err)
	}
	for _, tail := range []string{"echo $x\n", "echo 'bad\n", "\xff\000echo x\n"} {
		src := []byte("#" + strings.Repeat("a", 4094) + "🙂\nx='日本語'\n" + strings.Repeat("echo $x\n", 600) + tail)
		whole := p.Parse(src, nil)
		got := Parse(p, src)
		if whole == nil || got == nil {
			t.Fatal("nil parse")
		}
		equalSubtrees(t, whole.RootNode(), got.RootNode())
		whole.Close()
		got.Close()
	}
}

func equalSubtrees(t *testing.T, want, got *ts.Node) {
	if want.Kind() != got.Kind() || want.Range() != got.Range() || want.ChildCount() != got.ChildCount() ||
		want.IsMissing() != got.IsMissing() || want.IsError() != got.IsError() {
		t.Fatalf("parse changed: %s %v vs %s %v", want.Kind(), want.Range(), got.Kind(), got.Range())
	}
	for i := uint(0); i < want.ChildCount(); i++ {
		equalSubtrees(t, want.Child(i), got.Child(i))
	}
}
