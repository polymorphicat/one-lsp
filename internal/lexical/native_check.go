package lexical

import (
	"context"
	"fmt"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type nativeSignature struct {
	template string
	types    []string
}

type nativeCall struct {
	at       protocol.Position
	template string
	args     []nativeArg
}
type nativeArg struct {
	plainString bool
	kind        string
	span        protocol.Range
}

func numericType(name string) bool {
	return name == "size_t" || cArithmeticFamily(name) != ""
}

// Extract signatures once per referenced header, and only for the lifetime
// of this diagnostic request. Preserve byte coordinates across UTF-16 text.
func (idx *Index) nativeFacts(path string, data []byte, wantCalls bool) (map[protocol.Position]nativeSignature, []nativeCall) {
	parser := ts.NewParser()
	defer parser.Close()
	if parser.SetLanguage(Grammar(path)) != nil {
		return nil, nil
	}
	var tree *ts.Tree
	if Language(path) == "c" {
		tree, _ = parseActiveC(parser, data)
	} else {
		tree = parser.Parse(data, nil)
	}
	if tree == nil {
		return nil, nil
	}
	defer tree.Close()
	pos := syntax.Positions(data)
	signatures := map[protocol.Position]nativeSignature{}
	var calls []nativeCall
	var facts *nativeArgumentFacts
	// A .h file may belong to either language. Only .c callers use C conversions.
	isC := !cppSource(path)
	if f := idx.files[path]; wantCalls && f != nil && (isC || f.lang == "cpp") {
		facts = &nativeArgumentFacts{idx: idx, file: f, src: data, pos: pos}
	}
	text := func(n *ts.Node) string {
		if n == nil {
			return ""
		}
		return n.Utf8Text(data)
	}
	visit := func(n *ts.Node) {
		kind := n.Kind()
		variable := facts != nil && (isC || !facts.file.partial) && (kind == "declaration" || kind == "parameter_declaration")
		if !variable && kind != "function_declarator" && kind != "call_expression" {
			return
		}
		// A recovery node can contain an apparently complete expression
		// which the parser discarded. Ignore those fragments.
		if tree.RootNode().HasError() {
			for p := n.Parent(); p != nil; p = p.Parent() {
				if p.IsError() {
					return
				}
			}
		}
		switch kind {
		case "declaration", "parameter_declaration":
			if !n.HasError() {
				facts.declaration(n)
			}
		case "function_declarator":
			id, params := declarator(n)
			if id == nil || params == nil || params.NamedChildCount() > 128 || n.HasError() {
				return
			}
			var sig nativeSignature
			if parent := n.Parent(); parent != nil && parent.Parent() != nil && parent.Parent().Kind() == "template_declaration" {
				t := parent.Parent().ChildByFieldName("parameters")
				if t != nil && t.NamedChildCount() == 1 && t.NamedChild(0).Kind() == "type_parameter_declaration" {
					sig.template = text(t.NamedChild(0).NamedChild(0))
				}
			}
			for i := uint(0); i < params.NamedChildCount(); i++ {
				p := params.NamedChild(i)
				if p.IsExtra() {
					continue
				}
				if p.Kind() != "parameter_declaration" && p.Kind() != "optional_parameter_declaration" {
					return
				}
				typ := text(p.ChildByFieldName("type"))
				if d := p.ChildByFieldName("declarator"); d != nil && d.Kind() != "identifier" {
					typ = cParameterPointer(typ, d)
				}
				sig.types = append(sig.types, typ)
			}
			signatures[pos(int(id.StartByte()))] = sig
		case "call_expression":
			if !wantCalls || len(calls) >= 1024 || n.HasError() {
				return
			}
			id, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
			if args == nil || args.NamedChildCount() > 128 {
				return
			}
			direct := id != nil && id.Kind() == "identifier"
			for id != nil && id.Kind() == "qualified_identifier" {
				id = id.ChildByFieldName("name")
			}
			var call nativeCall
			if id != nil && id.Kind() == "template_function" {
				if a := id.ChildByFieldName("arguments"); a != nil && a.NamedChildCount() == 1 {
					call.template = text(a.NamedChild(0))
				}
				id = id.ChildByFieldName("name")
			}
			if id == nil || id.Kind() != "identifier" {
				return
			}
			var block uintptr
			if facts != nil && (isC || len(facts.locals) > 0) {
				block = facts.callBlock(n)
				if isC && block == 0 {
					return
				}
			}
			call.at = pos(int(id.StartByte()))
			relevant := false
			for i := uint(0); i < args.NamedChildCount(); i++ {
				arg := args.NamedChild(i)
				if arg.IsExtra() {
					continue
				}
				var a nativeArg
				switch arg.Kind() {
				case "identifier":
					if facts != nil && direct {
						a.kind = facts.variable(id, arg, block)
					}
				case "pointer_expression":
					if isC && facts != nil && direct && text(arg.ChildByFieldName("operator")) == "&" {
						if local := arg.ChildByFieldName("argument"); local != nil && local.Kind() == "identifier" {
							a.kind = cPointerType(facts.variable(id, local, block))
						}
					}
				case "number_literal":
					if isC && cNonzeroInteger(text(arg)) {
						a.kind = "integer literal"
					}
				case "string_literal", "raw_string_literal", "concatenated_string":
					a.kind = "string literal"
					a.plainString = isC && arg.Kind() == "string_literal" && data[arg.StartByte()] == '"'
				case "null", "nullptr":
					if text(arg) == "nullptr" {
						a.kind = "nullptr"
					}
				}
				if a.kind != "" {
					relevant = true
					a.span = protocol.Range{Start: pos(int(arg.StartByte())), End: pos(int(arg.EndByte()))}
				}
				call.args = append(call.args, a)
			}
			if relevant && facts != nil && direct && facts.exportCount(text(id)) > 1 {
				return
			}
			if relevant {
				calls = append(calls, call)
			}
		}
	}
	cursor := tree.Walk()
	defer cursor.Close()
	for {
		visit(cursor.Node())
		if cursor.GotoFirstChild() {
			continue
		}
		for !cursor.GotoNextSibling() {
			if !cursor.GotoParent() {
				return signatures, calls
			}
		}
	}
}

// Only diagnose definite mismatches at known prototypes. A class, bool,
// overloaded call, macro, or dependent parameter may allow conversions.
func (idx *Index) NativeTypeProblems(ctx context.Context, uri string, data []byte, read func(string) []byte) []protocol.Diagnostic {
	local, calls := idx.nativeFacts(protocol.FilePath(uri), data, true)
	signatures := map[string]map[protocol.Position]nativeSignature{uri: local}
	remaining := (16 << 20) - len(data)
	var out []protocol.Diagnostic
	for _, call := range calls {
		if ctx != nil && ctx.Err() != nil || len(out) >= 100 {
			break
		}
		hits := idx.Definition(uri, call.at)
		if len(hits) != 1 {
			continue
		}
		hit := hits[0]
		dest := idx.files[protocol.FilePath(hit.URI)]
		if dest == nil {
			continue
		}
		sigs, ok := signatures[hit.URI]
		if !ok {
			if len(signatures) >= 64 || remaining <= 0 {
				break
			}
			path := protocol.FilePath(hit.URI)
			src := read(path)
			remaining -= len(src)
			if src != nil && remaining >= 0 {
				sigs, _ = idx.nativeFacts(path, src, false)
			}
			signatures[hit.URI] = sigs
		}
		sig, ok := sigs[hit.Range.Start]
		if !ok || len(sig.types) != len(call.args) {
			continue
		}
		for i, arg := range call.args {
			if arg.kind == "" {
				continue
			}
			want := sig.types[i]
			if sig.template != "" && want == sig.template {
				want = call.template
			}
			if !arg.mismatches(want) {
				continue
			}
			out = append(out, protocol.Diagnostic{Range: arg.span, Code: "native.argument", Source: "one-lsp-cpp", Severity: 1, Message: fmt.Sprintf("Argument %d expects %s, found %s", i+1, want, arg.kind)})
			break
		}
	}
	return out
}
