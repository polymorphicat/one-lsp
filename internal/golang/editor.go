package golang

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"strings"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Highlights stay within one checked unit. Asking for the workspace's
// references here would needlessly load the reverse import graph.
func (idx *Index) Highlights(uri string, p protocol.Position) []protocol.Location {
	u := idx.checkedFile(protocol.FilePath(uri))
	b := u.at(p)
	if b == nil {
		return nil
	}
	var out []protocol.Location
	for _, r := range u.refs {
		if r.obj == b.obj {
			out = append(out, protocol.Location{URI: uri, Range: r.span})
		}
	}
	return out
}

func (idx *Index) TypeDefinition(uri string, p protocol.Position) []protocol.Location {
	u := idx.checkedFile(protocol.FilePath(uri))
	b := u.at(p)
	if b == nil || b.obj.Type() == nil {
		return nil
	}
	t := types.Unalias(u.typeOf(b))
	if fn, ok := t.(*types.Signature); ok && fn.Results().Len() == 1 {
		t = types.Unalias(fn.Results().At(0).Type())
	}
	for {
		switch n := t.(type) {
		case *types.Pointer:
			t = types.Unalias(n.Elem())
		case *types.Named:
			if loc := idx.location(n.Obj()); loc.URI != "" {
				return []protocol.Location{loc}
			}
			return nil
		default:
			return nil
		}
	}
}

// Use the AST only to select the innermost call and argument, and obtain
// its actual function object from the same checked file used by hover.
func (idx *Index) SignatureHelp(uri string, p protocol.Position) any {
	path := protocol.FilePath(uri)
	src := idx.files[path]
	if src == nil {
		return nil
	}
	data := src.read()
	off, ok := protocol.Offset(string(data), p)
	if !ok {
		return nil
	}
	fs := token.NewFileSet()
	file, _ := parser.ParseFile(fs, path, data, parseMode)
	if file == nil {
		return nil
	}
	tf := fs.File(file.Pos())
	if tf == nil {
		return nil
	}
	cursor := tf.Pos(off)
	var call *ast.CallExpr
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil || cursor < n.Pos() || cursor > n.End() {
			return false
		}
		if c, ok := n.(*ast.CallExpr); ok && c.Lparen < cursor && cursor <= c.Rparen {
			call = c
		}
		return true
	})
	if call == nil {
		return nil
	}
	id := baseName(call.Fun)
	if id == nil {
		return nil
	}
	u := idx.checkedFile(path)
	b := u.at(columns(data).position(tf, id.Pos()))
	if b == nil || b.obj.Type() == nil {
		return nil
	}
	sig, ok := u.typeOf(b).Underlying().(*types.Signature)
	if !ok {
		return nil
	}
	active := 0
	for i := len(call.Args) - 1; i >= 0; i-- {
		arg := call.Args[i]
		if cursor < arg.Pos() {
			continue
		}
		active = i
		if cursor > arg.End() && followsComma(data[tf.Offset(arg.End()):off]) {
			active++
		}
		break
	}
	params := []map[string]string{}
	for i := 0; i < sig.Params().Len(); i++ {
		param := sig.Params().At(i)
		label := types.TypeString(param.Type(), u.qualify)
		if sig.Variadic() && i == sig.Params().Len()-1 {
			label = "..." + strings.TrimPrefix(label, "[]")
		}
		if param.Name() != "" {
			label = param.Name() + " " + label
		}
		params = append(params, map[string]string{"label": label})
	}
	label := id.Name + strings.TrimPrefix(types.TypeString(sig, u.qualify), "func")
	return map[string]any{"signatures": []any{map[string]any{"label": label, "parameters": params}}, "activeSignature": 0, "activeParameter": max(0, min(active, len(params)-1))}
}

// Only the gap after the nearest argument matters. A comma in a comment
// does not advance the active parameter.
func followsComma(gap []byte) bool {
	if !bytes.ContainsRune(gap, '/') {
		return bytes.ContainsRune(gap, ',')
	}
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(gap)), gap, func(token.Position, string) {}, 0)
	_, tok, _ := s.Scan()
	return tok == token.COMMA
}

func Format(text string) []protocol.TextEdit {
	data, err := format.Source([]byte(text))
	if err != nil || string(data) == text {
		return []protocol.TextEdit{}
	}
	last := text[strings.LastIndexByte(text, '\n')+1:]
	end := protocol.Position{Line: uint32(strings.Count(text, "\n")), Character: uint32(len(utf16.Encode([]rune(last))))}
	return []protocol.TextEdit{{Range: protocol.Range{End: end}, NewText: string(data)}}
}
