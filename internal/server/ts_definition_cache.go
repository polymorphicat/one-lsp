package server

import tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"

// Remember only unambiguous answers for open files. The file set is owned
// by the editor and replaced when a resolution candidate appears or vanishes.
const tsDefinitionCacheBudget = 256 << 10

func (e *tsEditor) definition(v *typeView, in *tsInput, name string, at tsbridge.Position) (tsbridge.MemberResult, bool) {
	if e == nil || in.files != e.files {
		return tsbridge.MemberResult{}, false
	}
	for _, d := range e.definitions {
		if d != nil && d.at == at && d.active == name && d.validInputs(v, in) {
			return tsbridge.MemberResult{Sites: []tsbridge.Site{d.target}}, true
		}
	}
	return tsbridge.MemberResult{}, false
}

func (e *tsEditor) storeDefinition(in *tsInput, name string, at tsbridge.Position, result tsbridge.MemberResult) {
	if e == nil || in.files != e.files || len(result.Sites) != 1 || in.unavailable || in.ctx.Err() != nil {
		return
	}
	target := result.Sites[0]
	if _, ok := in.loaded[target.Path]; !ok {
		return
	}
	d := newTSQuerySnapshot(target, in.config, name, at)
	if !d.remember(in) || d.size > tsDefinitionCacheBudget {
		return
	}
	previous := e.definitions
	clear(e.definitions[:])
	e.definitions[0] = d
	remaining := tsDefinitionCacheBudget - d.size
	next := 1
	for _, older := range previous {
		if older == nil || next == len(e.definitions) {
			break
		}
		if older.size > remaining || older.active == name && older.at == at {
			continue
		}
		e.definitions[next] = older
		remaining -= older.size
		next++
	}
}
