package syntax

import (
	"unicode/utf8"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Parse bounds the copies kept by go-tree-sitter until a parse returns.
// Its default reader copies the entire remaining input on every seek. Some
// grammars seek backwards at almost every token. Keep sequential reads large
// until the first overlapping read, then use small windows for this tree.
func Parse(p *ts.Parser, src []byte) *ts.Tree {
	input := treeInput{src: src, size: 4096}
	return p.ParseWithOptions(input.read, nil, nil)
}

type treeInput struct {
	src       []byte
	size, end int
}

func (in *treeInput) read(offset int, _ ts.Point) []byte {
	if offset < 0 || offset >= len(in.src) {
		return nil
	}
	if offset < in.end {
		in.size = 256
	}
	end := min(len(in.src), offset+in.size)
	// Keep a UTF-8 sequence together without scanning unbounded runs of
	// malformed continuation bytes. Offsets always refer to the original input.
	for limit := min(len(in.src), end+utf8.UTFMax-1); end < limit && !utf8.RuneStart(in.src[end]); end++ {
	}
	in.end = end
	return in.src[offset:end]
}
