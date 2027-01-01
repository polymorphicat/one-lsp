package tsbridge

import (
	"regexp"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/parser"
)

// The pinned parser treats Closure function(T): R as an incomplete declaration
// of a function called "(Missing)". Retry only JSDoc type references,
// never occurrences in executable code, quoted text or ordinary comments.
// A single named parameter type needs a spare space after the colon to keep
// that type, the result and all later byte and UTF-16 positions unchanged.
var closureCallback = regexp.MustCompile(`function\(([A-Za-z_$][A-Za-z0-9_$]*(?:\.[A-Za-z_$][A-Za-z0-9_$]*)*)?\):[ \t]`)

func withClosureCallbacks(file *ast.SourceFile) *ast.SourceFile {
	if !strings.Contains(file.Text(), "/**") || !strings.Contains(file.Text(), "function(") {
		return file
	}
	const limit = 128
	matches := closureCallback.FindAllStringSubmatchIndex(file.Text(), limit+1)
	if len(matches) > limit {
		return file
	}
	var source []byte
	for _, match := range matches {
		start := match[0]
		// A property tag can silently parse the word "function" as a
		// type reference. No parser diagnostic is required in that case.
		token := astnav.GetTokenAtPosition(file, start)
		if token == nil || !ast.IsIdentifier(token) || token.Text() != "function" || token.End() != start+len("function") ||
			ast.FindAncestor(token, ast.IsJSDocTypeExpression) == nil {
			continue
		}
		if source == nil {
			source = []byte(file.Text())
		}
		// Write spaces only over the keyword. Preserve all existing type
		// spellings and reserve an anonymous parameter slot for the checker.
		if match[2] < 0 {
			copy(source[start:], "        (")
		} else {
			copy(source[start:], "   (arg0:")
		}
		copy(source[match[1]-3:], ")=>")
	}
	if source == nil {
		return file
	}
	return parser.ParseSourceFile(file.ParseOptions(), string(source), file.ScriptKind)
}

func jsdocIssue(file *ast.SourceFile, issue *ast.Diagnostic) bool {
	token := astnav.GetTokenAtPosition(file, issue.Pos())
	return token != nil && ast.FindAncestor(token, (*ast.Node).IsJSDoc) != nil
}

// The parser copies JSDoc parameter types into the signature but leaves
// the tag's name in the comment. Bind it only to a matching formal in this
// function. Prose, nested properties and unmatched tags are not references.
func (w *walker) jsdocParameters(fn *ast.Node) {
	if len(fn.Parameters()) == 0 {
		return
	}
	docs := fn.JSDoc(nil)
	if len(docs) == 0 && ast.IsFunctionExpressionOrArrowFunction(fn) {
		host := fn.Parent
		if ast.IsVariableDeclaration(host) && host.Initializer() == fn && ast.IsVariableDeclarationList(host.Parent) {
			list := host.Parent.AsVariableDeclarationList().Declarations.Nodes
			if len(list) > 0 && list[0] == host && ast.IsVariableStatement(host.Parent.Parent) {
				docs = host.Parent.Parent.JSDoc(nil)
			}
		} else if (ast.IsPropertyDeclaration(host) || ast.IsPropertyAssignment(host)) && host.Initializer() == fn {
			docs = host.JSDoc(nil)
		}
	}
	if len(docs) == 0 {
		return
	}
	tags := docs[len(docs)-1].AsJSDoc().Tags
	if tags == nil {
		return
	}
	for _, tag := range tags.Nodes {
		if !ast.IsJSDocParameterTag(tag) || tag.Name() == nil || !ast.IsIdentifier(tag.Name()) {
			continue
		}
		for _, param := range fn.Parameters() {
			if id := param.Name(); id != nil && ast.IsIdentifier(id) && id.Text() == tag.Name().Text() {
				w.Use(w.token(tag.Name()), id.Text(), "")
				break
			}
		}
	}
}
