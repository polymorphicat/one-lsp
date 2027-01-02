package server

import "crypto/sha256"

const tsCallerReadBatch = 128

// A live search drains one batch before dispatching any queued definition.
// Neither the scratch buffers nor an in-flight job may cross that boundary.
type tsCallerReads struct {
	files   []tsCallerRead
	readers tsReadGroup
	pending *tsReferenceCache
}

type tsCallerRead struct {
	input                 tsProjectInput
	declaration, wantHint bool
	hint                  *tsWordHint
	digest                [sha256.Size]byte
	missing               bool
	match                 bool
	size                  int
}

func (b *tsCallerReads) flush(v *typeView, in *tsInput, check func(string, bool, []byte) bool, matches []tsCaller) []tsCaller {
	if len(b.files) == 0 {
		return matches
	}
	// The graph does not change until all readers have joined. The ordinary
	// first-read path checks scope, indexed versions and open documents.
	ctx, loaded := in.ctx, in.loaded
	visit := func(i int, read tsProjectReader) bool {
		f := &b.files[i]
		var data []byte
		if text, ok := loaded[f.input.name]; ok {
			data = []byte(text)
		} else {
			data = read(&f.input, false)
		}
		if data == nil || ctx.Err() != nil {
			f.missing = true
			return ctx.Err() == nil
		}
		if f.wantHint {
			f.hint = newTSWordHint(data)
			f.digest = f.hint.digest
		} else if b.pending != nil {
			f.digest = sha256.Sum256(data)
		}
		f.size = len(data)
		f.match = check(f.input.name, f.declaration, data)
		return true
	}
	if len(b.files) < 8 {
		// A sparse warm scan often costs less than launching workers.
		read := func(f *tsProjectInput, _ bool) []byte { return v.read(f.path) }
		for i := range b.files {
			if !visit(i, read) {
				return nil
			}
		}
	} else if !b.readers.run(ctx, len(b.files), v.projectReader, visit) {
		return nil
	}
	if ctx.Err() != nil {
		return nil
	}
	// Recheck the shared hint budget in enumeration order. No worker ever
	// publishes a hint, even if the search is cancelled partway through.
	for i := range b.files {
		f := &b.files[i]
		v.manifest.storeTSWords(f.input.path, f.hint)
		// Negative candidates are inputs too. If any evidence is missing
		// or exceeds the existing result budget, finish without caching.
		if b.pending != nil && (f.missing || !b.pending.rememberDigest(f.input.name, f.digest)) {
			b.pending = nil
		}
		if f.match {
			matches = append(matches, tsCaller{f.input.name, f.size})
		}
	}
	clear(b.files)
	b.files = b.files[:0]
	return matches
}
