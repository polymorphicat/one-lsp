package jvm

import "github.com/polymorphicat/one-lsp/internal/protocol"

func (idx *Index) DocumentSymbols(uri string) []*protocol.DocumentSymbol {
	var symbols []protocol.DocumentSymbol
	if f := idx.files[uri]; f != nil {
		symbols = make([]protocol.DocumentSymbol, 0, len(f.symbols))
		for _, d := range f.symbols {
			if d.local && !d.scriptLocal {
				continue
			}
			symbols = append(symbols, protocol.DocumentSymbol{
				Name: d.name, Kind: d.kind, Range: d.extent, Selection: d.selection,
			})
		}
	}
	return protocol.SymbolTree(symbols)
}
