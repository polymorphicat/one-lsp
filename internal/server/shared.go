package server

import (
	"sync"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Pool owns only immutable, saved file scans. Paths matter for symbol URIs,
// build constraints and Kotlin source sets. Different versions can coexist
// while two clients observe a disk change at different times.
type Pool struct {
	mu     sync.Mutex
	files  map[sharedKey]*scan
	memory *ScanMemory // non-nil only while sampling, protected by mu
}

type sharedKey struct {
	uri string
	key indexcache.Key
}

type scan struct {
	once       sync.Once
	refs       int // under Pool.mu, one per workspace regardless of repeated scans
	state      protocol.ParseState
	err        error
	goFile     golang.DiskFile
	syntaxFile lexical.DiskFile
	jvmFile    jvm.DiskFile
}

type poolStatus struct {
	Resident int `json:"residentFiles"`
	Owned    int `json:"sessionFiles"`
	Reused   int `json:"reuseHits"`
}

func (w *workspace) poolStatus() *poolStatus {
	if w.pool == nil {
		return nil
	}
	w.pool.mu.Lock()
	defer w.pool.mu.Unlock()
	return &poolStatus{len(w.pool.files), len(w.leases), w.reused}
}

func (w *workspace) release(uri string) {
	key, ok := w.leases[uri]
	if !ok {
		return
	}
	delete(w.leases, uri)
	p := w.pool
	p.mu.Lock()
	id := sharedKey{uri, key}
	f := p.files[id]
	if p.memory != nil && f.refs <= 2 {
		p.memory.adjust(f, f.refs == 2, -1)
	}
	f.refs--
	if f.refs == 0 {
		delete(p.files, id)
	}
	p.mu.Unlock()
}

func (w *workspace) close() {
	w.manifest.releaseTSProject()
	w.rust.Close()
	for uri := range w.leases {
		w.release(uri)
	}
	w.cache.Close()
	*w = workspace{}
}

func (w *workspace) indexDisk(uri string, data []byte, key indexcache.Key) (protocol.ParseState, error) {
	key = w.syntax.NativeCacheKey(filePath(uri), key)
	// A tag-excluded file cannot borrow another session's selected scan.
	if w.pool != nil && language(filePath(uri)) == "go" && !w.goIndex.Selected(filePath(uri), data) {
		w.release(uri)
		return w.indexFile(uri, data, false, key)
	}
	if w.pool == nil || !source(filePath(uri)) {
		return w.indexFile(uri, data, false, key)
	}
	if w.leases == nil {
		w.leases = make(map[string]indexcache.Key)
	}
	old, owned := w.leases[uri]
	if owned && old != key {
		w.release(uri)
		owned = false
	}
	id := sharedKey{uri, key}
	p := w.pool
	p.mu.Lock()
	if p.files == nil {
		p.files = make(map[sharedKey]*scan)
	}
	f := p.files[id]
	if f == nil {
		f = &scan{}
		p.files[id] = f
	}
	if !owned {
		f.refs++
		if p.memory != nil && f.refs == 2 {
			p.memory.adjust(f, true, 1)
		}
		w.leases[uri] = key
	}
	p.mu.Unlock()

	// Never hold the pool lock across parsing, disk I/O or SQLite.
	built := false
	lang := language(filePath(uri))
	f.once.Do(func() {
		built = true
		f.state, f.err = w.indexFile(uri, data, false, key)
		if f.err == nil && (f.state == protocol.Parsed || f.state == protocol.Partial) {
			// Publish only the immutable handle under mu. A sampler enabled
			// mid-scan must see either no handle or a fully accounted scan.
			p.mu.Lock()
			switch lang {
			case "go":
				f.goFile = w.goIndex.DiskFile(uri)
			case "lexical":
				f.syntaxFile = w.syntax.DiskFile(uri)
			default:
				f.jvmFile = w.index.DiskFile(uri)
			}
			if p.memory != nil {
				p.memory.add(f)
			}
			p.mu.Unlock()
		}
	})
	if lang == "go" && f.state == protocol.Failed && f.err == nil {
		w.release(uri)
		if !built {
			return w.indexFile(uri, data, false, key)
		}
		return f.state, nil
	}
	if f.err != nil || f.state != protocol.Parsed && f.state != protocol.Partial {
		w.remove(uri)
	} else if !built {
		switch lang {
		case "go":
			w.goIndex.Attach(f.goFile)
		case "lexical":
			w.syntax.Attach(f.syntaxFile)
		default:
			w.index.Attach(f.jvmFile)
		}
		if w.graph != nil && lang != "lexical" {
			w.graph.Update(uri, w.engine(uri).RPCFile(uri))
		}
		w.reused++
	}
	return f.state, f.err
}
