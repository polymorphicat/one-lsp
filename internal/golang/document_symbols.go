package golang

import "github.com/polymorphicat/one-lsp/internal/protocol"

// DocumentSymbols reuses the offsets recorded from Go's AST, including fields
// and interface members. Methods with a receiver can live in another file.
func (idx *Index) DocumentSymbols(uri string) []*protocol.DocumentSymbol {
	var symbols []protocol.DocumentSymbol
	if f := idx.files[protocol.FilePath(uri)]; f != nil {
		symbols = make([]protocol.DocumentSymbol, 0, len(f.outline))
		for _, d := range f.outline {
			symbols = append(symbols, protocol.DocumentSymbol{
				Name: d.Name, Kind: d.Kind, Range: d.Range, Selection: d.Selection,
			})
		}
	}
	return protocol.SymbolTree(symbols)
}
