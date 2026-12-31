package server

import (
	"errors"
	"path/filepath"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Compiler requests have the same root, unsaved overlays and limits as diagnostics.
func (v *typeView) javascriptInfo(path, text string, q tsbridge.MemberQuery) (tsbridge.JavaScriptInfo, bool) {
	var empty tsbridge.JavaScriptInfo
	offset, valid := protocol.Offset(text, protocol.Position(q.At))
	if !valid || text == "" {
		return empty, false
	}
	in, _ := v.tsInput(path, true, text)
	if in == nil {
		return empty, false
	}
	q.Offset = offset
	info, ok := tsbridge.JavaScript(in.ctx, filepath.ToSlash(path), in.config, in.files, in.read, q)
	return info, ok && !in.limited && in.ctx.Err() == nil
}

func (s *session) javascriptQuery(method, path string, at protocol.Position) (any, bool) {
	if method == "textDocument/completion" && s.accepts(path) && s.inScope(path) {
		return s.tsMemberQuery(method, fileURI(path), params{Position: at})
	}
	if method != "textDocument/hover" && method != "textDocument/signatureHelp" {
		return nil, false
	}
	v := s.typeView()
	info, ok := v.javascriptInfo(path, string(v.read(path)), tsbridge.MemberQuery{Method: method, At: tsbridge.Position(at)})
	if !ok {
		return nil, false
	}
	if info.Signature != nil {
		return info.Signature, true
	}
	return protocol.Hover{Contents: info.Hover, Range: tsRange(info.Range)}, true
}

// Once an explicit alias is selected, never fall through to a workspace-wide
// rename of the underlying declaration, even if a re-export has the same name.
func (s *session) javascriptAlias(uri string, at protocol.Position, name string) (tsbridge.MemberResult, bool, error) {
	text, err := s.renameText(uri)
	if err != nil || !s.syntax.ImportAlias(uri, text, at) {
		return tsbridge.MemberResult{}, false, err
	}
	v := s.typeView()
	info, ok := v.javascriptInfo(filePath(uri), text, tsbridge.MemberQuery{Method: "textDocument/rename", At: tsbridge.Position(at), NewName: name})
	if !ok {
		return tsbridge.MemberResult{}, true, errors.New("cannot safely rename this JavaScript import alias")
	}
	return info.MemberResult, true, nil
}
