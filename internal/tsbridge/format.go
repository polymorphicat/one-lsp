package tsbridge

import (
	"context"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/format"
	"github.com/microsoft/typescript-go/internal/ls/lsutil"
	"github.com/microsoft/typescript-go/internal/parser"
	"github.com/microsoft/typescript-go/internal/tspath"
)

func parseBuffer(name, text string) *ast.SourceFile {
	return parser.ParseSourceFile(ast.SourceFileParseOptions{
		FileName: name, Path: tspath.Path(name),
	}, text, core.GetScriptKindFromFileName(name))
}

// FormatEdit uses the same UTF-8 byte offsets as Diagnostic.
type FormatEdit struct {
	Start, End int
	Text       string
}

// Format parses only the current buffer. It never opens a project, reads a
// config, or builds a type checker. Keep line breaks and semicolons untouched.
func Format(name, text string, tabSize int, insertSpaces bool) (edits []FormatEdit, ok bool) {
	if len(text) > 1<<20 || tabSize < 1 || tabSize > 16 {
		return nil, false
	}
	defer func() {
		if recover() != nil {
			edits, ok = nil, false
		}
	}()
	file := parseBuffer(name, text)
	if !soundSyntax(file) {
		return nil, false
	}
	opts := lsutil.GetDefaultFormatCodeSettings()
	opts.TabSize, opts.IndentSize = tabSize, tabSize
	opts.ConvertTabsToSpaces = core.BoolToTristate(insertSpaces)
	opts.TrimTrailingWhitespace = core.TSFalse
	ctx := format.WithFormatCodeSettings(context.Background(), opts, "\n")
	last, budget := 0, 1<<20
	for _, e := range format.FormatDocument(ctx, file) {
		start, end := e.Pos(), e.End()
		budget -= len(e.NewText)
		if start < last || end < start || end > len(text) || len(edits) >= 16384 || budget < 0 {
			return nil, false
		}
		if strings.Trim(text[start:end], " \t") != "" || strings.Trim(e.NewText, " \t") != "" {
			return nil, false
		}
		if text[start:end] != e.NewText {
			edits = append(edits, FormatEdit{Start: start, End: end, Text: e.NewText})
		}
		last = end
	}
	return edits, true
}

func soundSyntax(file *ast.SourceFile) bool {
	// Closure-style JSDoc can trigger parser diagnostics in valid JS.
	// Require a sound code tree and tolerate errors only inside that comment.
	for _, issues := range [][]*ast.Diagnostic{file.Diagnostics(), file.JSDiagnostics()} {
		if len(issues) > 128 {
			return false
		}
		for _, issue := range issues {
			token := astnav.GetTokenAtPosition(file, issue.Pos())
			if ast.FindAncestor(token, (*ast.Node).IsJSDoc) == nil {
				return false
			}
		}
	}
	return true
}
