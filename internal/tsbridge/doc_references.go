package tsbridge

import (
	"context"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// LocalDocReferences supplements lexical uses in a declaration's own file.
// A spelling match is only a candidate. The parser must identify a JSDoc
// name and the checker must bind it to this exact local declaration.
func LocalDocReferences(ctx context.Context, name, text string, start, end int) (sites []Site) {
	defer func() {
		if recover() != nil || ctx.Err() != nil {
			sites = nil
		}
	}()
	if start < 0 || end <= start || end > len(text) || ctx.Err() != nil {
		return nil
	}
	word := text[start:end]
	var candidates []int
	for offset := 0; offset < len(text); {
		index := strings.IndexByte(text[offset:], '@')
		if index < 0 {
			break
		}
		offset += index + 1
		length := strings.IndexAny(text[offset:min(offset+10, len(text))], " \t")
		if length < 0 {
			continue
		}
		switch text[offset : offset+length] {
		case "see", "link", "linkcode", "linkplain":
		default:
			continue
		}
		rest := strings.TrimLeft(text[offset+length:], " \t")
		if strings.HasPrefix(rest, word) {
			if len(candidates) >= 256 {
				return nil
			}
			candidates = append(candidates, len(text)-len(rest))
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	files := NewFileSet(map[string]string{name: text})
	opts, _ := programOptions([]string{name}, "", false, files, func(path string) (string, bool) { return text, path == name }, false)
	prog := compiler.NewProgram(opts)
	file := prog.GetSourceFile(name)
	if file == nil || !soundSyntax(file) {
		return nil
	}
	node := astnav.GetTouchingPropertyName(file, start)
	if node == nil || !ast.IsIdentifier(node) || !ast.IsDeclarationName(node) || node.End() != end || node.Text() != word {
		return nil
	}
	c, done := prog.GetTypeCheckerForFile(ctx, file)
	defer done()
	symbol := c.GetSymbolAtLocation(node)
	if symbol == nil || len(symbol.Declarations) != 1 || symbol.Declarations[0] != node.Parent {
		return nil
	}
	_, host := newLanguageService(prog, name)
	conv := host.Converters()
	for _, pos := range candidates {
		if ctx.Err() != nil {
			return nil
		}
		n := astnav.GetTouchingPropertyName(file, pos)
		if n != nil && ast.IsIdentifier(n) && n.Text() == word && ast.IsJSDocNameReferenceContext(n) && c.GetSymbolAtLocation(n) == symbol {
			sites = append(sites, memberSite(conv, file, n))
		}
	}
	return sites
}
