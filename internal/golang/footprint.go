package golang

import (
	"go/token"
	"go/types"

	"github.com/polymorphicat/one-lsp/internal/footprint"
)

// Usage includes editor overlays and cached local and imported packages.
// Never initiate type checking or walk go/types graphs for a status request.
func (idx *Index) Usage() footprint.Usage {
	usage := footprint.Usage{Files: len(idx.files), Bytes: idx.sourceBytes + idx.checkedBytes + idx.plans.bytes + idx.reverse.bytes}
	if idx.callers != nil {
		usage.Bytes += idx.callers.bytes
	}
	return usage
}

// CheckMemory counts cached packages and their estimated bookkeeping, not
// the entire graph of go/types objects reachable through a package.
type CheckMemory struct {
	Packages       int    `json:"packages"`
	EstimatedBytes uint64 `json:"estimatedBytes"`
}

func (idx *Index) CheckMemory() CheckMemory {
	return CheckMemory{Packages: len(idx.packages), EstimatedBytes: idx.checkedBytes}
}

func (s *source) estimate() uint64 {
	n := footprint.Size[source]() + uint64(len(s.path)) + footprint.Slice(s.overlay)
	n += footprint.Strings(s.imports) + footprint.Slice(s.outline)
	for i, item := range s.outline {
		// Outline items share their source URI.
		if i == 0 {
			n += uint64(len(item.URI))
		}
		n += uint64(len(item.Name) + len(item.Detail))
	}
	if s.rpc != nil {
		n += footprint.Slice(s.rpc.Notes) + footprint.Slice(s.rpc.Calls)
	}
	return n
}

func (c *checked) estimate() uint64 {
	n := footprint.Size[checked]() + footprint.Entries(c.files) + footprint.Entries(c.deps) + uint64(len(c.decl.URI))
	// Each lookup directory also holds this check's key in Index.importers.
	n += uint64(len(c.deps)) * footprint.Size[string]()
	if c.pkg != nil {
		n += footprint.Size[types.Package]()
	}
	for path, u := range c.files {
		n += footprint.Size[unit]() + footprint.Size[token.File]() + uint64(len(path))
		n += footprint.Slice(u.problems) + footprint.Entries(u.signatures) + footprint.Entries(u.receivers)
		for _, d := range u.problems {
			n += uint64(len(d.Message))
		}
		n += footprint.Slice(u.file.Lines()) + footprint.Slice(u.cols) + footprint.Slice(u.refs) + footprint.Slice(u.imports)
	}
	return n
}
