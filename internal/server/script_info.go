package server

import (
	"errors"
	"path/filepath"
	"strings"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

// Compiler requests have the same root, unsaved overlays and limits as diagnostics.
func (v *typeView) scriptInfo(path, text string, q tsbridge.MemberQuery) (tsbridge.ScriptInfo, bool) {
	var empty tsbridge.ScriptInfo
	offset, valid := protocol.Offset(text, protocol.Position(q.At))
	if !valid || text == "" {
		return empty, false
	}
	q.JavaScript = sourceLanguage(path) == "javascript"
	in, _ := v.tsInput(path, q.JavaScript, text)
	if in == nil {
		return empty, false
	}
	if !q.JavaScript && q.Method != "textDocument/rename" {
		q.Cache = v.tsParseCache(path, in)
	}
	q.Offset = offset
	info, ok := tsbridge.Inspect(in.ctx, filepath.ToSlash(path), in.config, in.files, in.read, q)
	return info, ok && !in.limited && in.ctx.Err() == nil
}

// Reuse an unambiguous, explicitly typed function declaration. This avoids
// building a compiler graph on every comma of a simple call in a large project.
func (s *session) staticTSSignature(uri string, at protocol.Position, def protocol.Location, sig *syntax.Signature) bool {
	head, _, _ := strings.Cut(sig.Label, "(")
	function, overloaded := s.syntax.TSFunction(def)
	if !function || overloaded || strings.Contains(head, "<") || !strings.Contains(sig.Label, "):") {
		return false
	}
	for _, param := range sig.Parameters {
		name, _, typed := strings.Cut(param.Label, ":")
		if !typed || strings.TrimSpace(name) == "this" {
			return false
		}
	}
	data, _ := s.syntaxInput(uri)
	return data != nil && !s.syntax.ImportAlias(uri, string(data), at)
}

func (s *session) scriptQuery(method, uri string, at protocol.Position, load *loadQuery) (any, bool) {
	if method != "textDocument/hover" && method != "textDocument/signatureHelp" {
		return nil, false
	}
	path := filePath(uri)
	typed := sourceLanguage(path) == "typescript"
	if typed {
		var simple any
		if method == "textDocument/hover" {
			simple = s.sourceHover(uri, at)
		} else {
			simple = s.sourceHelp(load, uri, at)
		}
		if simple != nil {
			return simple, true
		}
	}
	v := s.typeView()
	info, ok := v.scriptInfo(path, string(v.read(path)), tsbridge.MemberQuery{Method: method, At: tsbridge.Position(at)})
	if !ok {
		// Only TypeScript has already tried the syntax fallback.
		return nil, typed
	}
	if info.Signature != nil {
		return info.Signature, true
	}
	return protocol.Hover{Contents: info.Hover, Range: tsRange(info.Range)}, true
}

// Once an explicit alias is selected, never fall through to a workspace-wide
// rename of the underlying declaration, even if a re-export has the same name.
func (s *session) scriptAlias(uri string, at protocol.Position, name string) (tsbridge.MemberResult, bool, error) {
	text, err := s.renameText(uri)
	if err != nil || !s.syntax.ImportAlias(uri, text, at) {
		return tsbridge.MemberResult{}, false, err
	}
	v := s.typeView()
	info, ok := v.scriptInfo(filePath(uri), text, tsbridge.MemberQuery{Method: "textDocument/rename", At: tsbridge.Position(at), NewName: name})
	if !ok {
		return tsbridge.MemberResult{}, true, errors.New("cannot safely rename this import alias")
	}
	return info.MemberResult, true, nil
}
