package server

import (
	"path/filepath"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func formatTypeScript(path, text string, tabSize int, insertSpaces bool) ([]protocol.TextEdit, bool) {
	changes, ok := tsbridge.Format(filepath.ToSlash(path), text, tabSize, insertSpaces)
	if !ok {
		return nil, false
	}
	edits := make([]protocol.TextEdit, 0, len(changes))
	if len(changes) == 0 {
		return edits, true
	}
	pos := syntax.Positions([]byte(text))
	for _, change := range changes {
		edits = append(edits, protocol.TextEdit{
			Range: protocol.Range{Start: pos(change.Start), End: pos(change.End)}, NewText: change.Text,
		})
	}
	return edits, true
}
