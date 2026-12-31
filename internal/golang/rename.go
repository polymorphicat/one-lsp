package golang

import (
	"context"
	"crypto/sha256"
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

type RenameTarget struct {
	Range       protocol.Range `json:"range"`
	Placeholder string         `json:"placeholder"`
}

// Only package functions are implicitly invoked as initializers or entry
// points. Methods named init or main are ordinary, explicitly called methods.
func specialFunction(fn *types.Func, name string) bool {
	return fn.Signature().Recv() == nil && (name == "init" || name == "main" && fn.Pkg().Name() == "main")
}

func (idx *Index) PrepareRename(uri string, at protocol.Position) *RenameTarget {
	b := idx.at(uri, at)
	if b == nil || !b.span.Contains(at) || b.obj.Pkg() == nil {
		return nil
	}
	switch x := b.obj.(type) {
	case *types.Func:
		if specialFunction(x, x.Name()) {
			return nil
		}
	case *types.Var, *types.Const, *types.TypeName:
	default:
		return nil
	}
	loc := idx.location(b.obj)
	path := protocol.FilePath(loc.URI)
	if idx.files[path] == nil || idx.module(filepath.Dir(path)) == "" || idx.isolated {
		return nil
	}
	if _, external := idx.external[filepath.Dir(path)]; external {
		return nil
	}
	return &RenameTarget{b.span, b.obj.Name()}
}

func conflict(loc protocol.Location, msg string) error {
	return fmt.Errorf("%s:%d:%d: %s", loc.URI, loc.Range.Start.Line+1, loc.Range.Start.Character+1, msg)
}

// Validate both the original and proposed workspace. The disposable index
// never mutates cached bindings, open documents, shared scans or disk.
func (idx *Index) Rename(ctx context.Context, uri string, at protocol.Position, name string) (map[string][]protocol.TextEdit, error) {
	target := idx.PrepareRename(uri, at)
	if target == nil || !token.IsIdentifier(name) || name == "_" {
		return nil, fmt.Errorf("unsupported rename target or identifier")
	}
	edits := map[string][]protocol.TextEdit{}
	if target.Placeholder == name {
		return edits, nil
	}
	obj := idx.at(uri, at).obj
	group := []types.Object{obj}
	if fn, ok := obj.(*types.Func); ok {
		if specialFunction(fn, name) {
			return nil, fmt.Errorf("rename would introduce the special function %s", name)
		}
		if recv := fn.Signature().Recv(); recv != nil {
			related := idx.associated(obj)
			if _, iface := recv.Type().Underlying().(*types.Interface); !iface && len(related) > 0 {
				return nil, conflict(idx.location(related[0]), "rename the interface method to preserve the implementation contract")
			}
			for _, method := range related {
				for _, contract := range idx.associated(method) {
					if idx.location(contract) != idx.location(obj) {
						return nil, conflict(idx.location(contract), "method also implements another interface")
					}
				}
			}
			group = append(group, related...)
		}
	}
	if len(idx.broken) != 0 {
		return nil, fmt.Errorf("workspace contains files without a valid package")
	}
	for _, member := range group {
		decl := idx.location(member)
		if idx.files[protocol.FilePath(decl.URI)] == nil {
			return nil, fmt.Errorf("declaration outside workspace")
		}
		for _, loc := range append(idx.uses(member, false), decl) {
			edits[loc.URI] = append(edits[loc.URI], protocol.TextEdit{Range: loc.Range, NewText: name})
		}
	}
	// Catch changes of meaning that compile successfully (e.g. a local starts
	// shadowing an outer declaration). Compare identity by source coordinates
	// after remapping all UTF-16 columns shifted by earlier edits.
	next := newIndex(idx.build, idx.cache)
	next.mods, next.works, next.options, next.invalidConfig = idx.mods, idx.works, idx.options, idx.invalidConfig
	paths := slices.Sorted(maps.Keys(idx.files))
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		uri := protocol.FileURI(path)
		if err := idx.checkRenameFile(uri); err != nil {
			return nil, err
		}
		src := idx.files[path]
		bytes := src.read()
		if sha256.Sum256(bytes) != src.digest {
			return nil, fmt.Errorf("stale input %s, refresh workspace", uri)
		}
		changes := edits[uri]
		if len(changes) == 0 {
			copy := *src
			copy.overlay = bytes
			next.install(&copy)
			continue
		}
		slices.SortFunc(changes, func(a, b protocol.TextEdit) int { return protocol.Compare(a.Range.Start, b.Range.Start) })
		text := string(bytes)
		for _, e := range slices.Backward(changes) {
			a, aok := protocol.Offset(text, e.Range.Start)
			b, bok := protocol.Offset(text, e.Range.End)
			if !aok || !bok || b < a || text[a:b] != target.Placeholder {
				return nil, fmt.Errorf("unverifiable edit in %s", uri)
			}
			text = text[:a] + name + text[b:]
		}
		next.Update(uri, []byte(text), true)
	}
	delta := len(utf16.Encode([]rune(name))) - len(utf16.Encode([]rune(target.Placeholder)))
	shift := func(loc protocol.Location) protocol.Position {
		p := loc.Range.Start
		for _, e := range edits[loc.URI] {
			if e.Range.Start.Line == loc.Range.Start.Line && e.Range.Start.Character < loc.Range.Start.Character {
				p.Character = uint32(int(p.Character) + delta)
			}
		}
		return p
	}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		uri := protocol.FileURI(path)
		if err := next.checkRenameFile(uri); err != nil {
			return nil, err
		}
		before, after := idx.checkedFile(path), next.checkedFile(path)
		if before == nil || after == nil || len(before.refs) != len(after.refs) {
			return nil, fmt.Errorf("bindings changed in %s", uri)
		}
		for i, r := range before.refs {
			a, b := idx.location(r.obj), next.location(after.refs[i].obj)
			if a.URI != b.URI || shift(a) != b.Range.Start {
				return nil, conflict(protocol.Location{URI: uri, Range: r.span}, "rename would change the binding of "+r.obj.Name())
			}
		}
	}
	return edits, nil
}

func (idx *Index) checkRenameFile(uri string) error {
	check, items := idx.Diagnostics(uri)
	if len(items) > 0 {
		return conflict(protocol.Location{URI: uri, Range: items[0].Range}, items[0].Message)
	}
	if check.State != "checked" {
		return fmt.Errorf("cannot verify %s: %s", uri, check.Reason)
	}
	return nil
}
