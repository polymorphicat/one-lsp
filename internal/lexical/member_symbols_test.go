package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestMemberSymbolsDoNotCreateBindings(t *testing.T) {
	const api = "file:///src/api.ts"
	const consumer = "file:///src/main.ts"
	const js = "file:///src/widget.cjs"
	const ts = `export interface Reader { readOnce(): void; readonly active: boolean }
export type Config = { wrapOnce(): void; nested: { innerField: number } };
export enum Direction { North, South }
export class Writer {
  /* 😀 */ saveOnce<T>(item: T) { const scratchValue = item; return item; }
  #privateField = 1;
  get statusValue() { return this.#privateField; }
  set statusValue(n: number) { this.#privateField = n; }
  rawValue = 1;
  [computedKey]() {}
}
function outer() { class Inner { localOnly() {} } return Inner; }
const obj = { literalOnly() {} };
const readOnce = 42;
readOnce;`
	const common = `const Widget = class { drawOnce() {} };
module.exports = Widget;`
	files := map[string]string{api: ts, js: common, consumer: "import { saveOnce } from './api'; saveOnce()"}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		for _, tc := range []struct {
			uri, name, container string
			kind                 int
		}{
			{api, "active", "Reader", 7}, {api, "wrapOnce", "Config", 6}, {api, "North", "Direction", 22},
			{api, "saveOnce", "Writer", 6}, {api, "#privateField", "Writer", 8}, {api, "rawValue", "Writer", 8},
			{js, "drawOnce", "Widget", 6},
		} {
			got := idx.Symbols("", strings.ToUpper(tc.name))
			before, _, _ := strings.Cut(files[tc.uri], tc.name)
			want := protocol.SymbolInfo{Name: tc.name, Kind: tc.kind, Container: tc.container,
				Location: protocol.Location{URI: tc.uri, Range: protocol.Range{Start: renamePosition(before), End: renamePosition(before + tc.name)}}}
			if !slices.Equal(got, []protocol.SymbolInfo{want}) {
				t.Errorf("cached=%t %s: got %v, want %v", cached, tc.name, got, want)
			}
		}
		for _, absent := range []string{"scratchValue", "computedKey", "innerField", "literalOnly", "localOnly"} {
			if got := idx.Symbols("", absent); len(got) > 0 {
				t.Errorf("invented declaration %s: %v", absent, got)
			}
		}
		for _, name := range []string{"statusValue", "readOnce"} {
			all := idx.Symbols(api, name)
			if len(all) != 2 || protocol.Compare(all[0].Location.Range.Start, all[1].Location.Range.Start) >= 0 {
				t.Errorf("%s: duplicate, missing or unordered symbols %v", name, all)
			}
		}
		at := renamePosition(ts[:strings.LastIndex(ts, "readOnce")])
		target := renamePosition(ts[:strings.Index(ts, "readOnce =")])
		if got := idx.Definition(api, at); len(got) != 1 || got[0].Range.Start != target {
			t.Errorf("method shadowed local variable: %v", got)
		}
		if got := idx.Definition(consumer, renamePosition("import { saveOnce } from './api'; ")); len(got) != 0 {
			t.Errorf("method became a named export: %v", got)
		}
		idx.Remove(js)
		if got := idx.Symbols("", "drawOnce"); len(got) != 0 || idx.Usage("javascript").Bytes != 0 {
			t.Errorf("removed file still indexed: %v", got)
		}
	}
}
