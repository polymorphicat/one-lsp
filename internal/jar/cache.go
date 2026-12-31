package jar

import (
	"archive/zip"
	"math"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
)

// Store offsets and the Kotlin package metadata only. Never restore a file
// path, open descriptor, decompressed class, or a project-specific view.
type directory struct {
	nested  *region
	modules []string
	classes []classEntry
}
type classEntry struct {
	name string
	region
}

func (d *directory) encode(e *indexcache.Encoder) {
	put := func(v region) {
		e.Uint(uint64(v.offset))
		e.Uint(uint64(v.size))
		e.Uint(uint64(v.compressed))
		e.Uint(uint64(v.crc))
		e.Uint(uint64(v.method))
	}
	if d.nested != nil {
		put(*d.nested)
	}
	e.Strings(d.modules)
	e.Count(len(d.classes))
	for _, v := range d.classes {
		e.Text(v.name)
		put(v.region)
	}
}
func (d *directory) decode(r *indexcache.Decoder, length int64, aar bool) {
	get := func(limit uint64) region {
		offset, size, compressed := r.Uint(), r.Uint(), r.Uint()
		crc, method := r.Uint(), r.Uint()
		if offset > uint64(length) || compressed > uint64(length)-offset || size > limit || compressed > 2*limit || crc > math.MaxUint32 || method != uint64(zip.Store) && method != uint64(zip.Deflate) {
			r.Reject()
			return region{}
		}
		return region{int64(offset), uint32(size), uint32(compressed), uint32(crc), uint16(method)}
	}
	if aar {
		nested := get(16 << 20)
		d.nested = &nested
		length = int64(nested.size)
	}
	d.modules = r.Strings()
	d.classes = make([]classEntry, r.Count(6))
	for i := range d.classes {
		d.classes[i] = classEntry{r.Text(), get(4 << 20)}
	}
}
