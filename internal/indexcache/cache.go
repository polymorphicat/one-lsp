// Package indexcache stores immutable per-input index records. The session owns
// the Cache. No workspace paths, editor buffers or cross-file bindings are keys.
package indexcache

import (
	"bytes"
	"crypto/sha256"
	"time"

	"github.com/golang/snappy"
)

// Store is the boundary for persistence adapters. A missing key returns (nil,
// nil). Get returns owned bytes. Put atomically replaces a batch and must not
// retain it. Different sessions can use independent handles to the same store.
type Store interface {
	Get(Key) ([]byte, error)
	Put([]Record) error
	Close() error
}

type Key [sha256.Size]byte
type Record struct {
	Key   Key
	Value []byte
}

// For separates languages, format versions and any path-dependent parser
// inputs from the content hash. Revisions are reusable across worktrees.
func For(context string, content [sha256.Size]byte) Key {
	h := sha256.New()
	h.Write([]byte(context))
	h.Write(content[:])
	var k Key
	h.Sum(k[:0])
	return k
}

type Kind int

const (
	Source Kind = iota
	Archive
)

type Counts struct {
	Hits   int `json:"hits"`
	Misses int `json:"misses"`
}
type Stats struct {
	Enabled   bool   `json:"enabled"`
	Files     Counts `json:"files"`
	Archives  Counts `json:"archives"`
	Writes    int    `json:"writes"`
	Errors    int    `json:"errors"`
	DiskBytes int64  `json:"diskBytes"`
	RestoreMS int64  `json:"restoreMs"`
}

type Cache struct {
	store    Store
	pending  map[Key][]byte
	buffered int
	stats    Stats
	restored time.Duration
}

func New(store Store) *Cache {
	return &Cache{store: store, pending: make(map[Key][]byte)}
}
func (c *Cache) Stats() Stats {
	if c == nil {
		return Stats{}
	}
	s := c.stats
	s.Enabled = c.store != nil
	s.RestoreMS = c.restored.Milliseconds()
	if disk, ok := c.store.(interface{ DiskBytes() int64 }); ok {
		s.DiskBytes = disk.DiskBytes()
	}
	return s
}

// Bound both the stored record and decompression. In particular, never trust
// a corrupt length prefix to allocate memory on startup.
const MaxRecord = 8 << 20

func checksum(key Key, data []byte) [32]byte {
	h := sha256.New()
	h.Write(key[:])
	h.Write(data)
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

func unpack(k Key, b []byte) ([]byte, bool) {
	if len(b) <= 32 || len(b) > MaxRecord {
		return nil, false
	}
	sum := checksum(k, b[32:])
	if !bytes.Equal(b[:32], sum[:]) {
		return nil, false
	}
	n, err := snappy.DecodedLen(b[32:])
	if err != nil || n <= 0 || n > MaxRecord {
		return nil, false
	}
	raw, err := snappy.Decode(nil, b[32:])
	return raw, err == nil
}

// Load only decodes candidates. Callers install them into the live index
// after this returns true, never while reading a partially decoded object.
func (c *Cache) Load(kind Kind, k Key, decode func(*Decoder)) bool {
	if c == nil || c.store == nil {
		return false
	}
	counts := &c.stats.Files
	if kind == Archive {
		counts = &c.stats.Archives
	}
	start := time.Now()
	b := c.pending[k]
	if b == nil {
		var err error
		b, err = c.store.Get(k)
		if err != nil {
			c.stats.Errors++
			b = nil
		}
	}
	if b != nil {
		if raw, ok := unpack(k, b); ok {
			d := Decoder{data: raw}
			decode(&d)
			if !d.invalid && len(d.data) == 0 {
				counts.Hits++
				c.restored += time.Since(start)
				return true
			}
		}
		c.stats.Errors++
	}
	counts.Misses++
	return false
}

// Save limits queued bytes and never holds a database transaction while
// parsing files. Failed batches can be discarded without losing user data.
func (c *Cache) Save(k Key, encode func(*Encoder)) {
	if c == nil || c.store == nil || c.pending[k] != nil {
		return
	}
	var e Encoder
	encode(&e)
	if e.invalid || len(e.data) == 0 || len(e.data) > MaxRecord {
		return
	}
	compressed := snappy.Encode(nil, e.data)
	if len(compressed)+32 > MaxRecord {
		return
	}
	sum := checksum(k, compressed)
	value := make([]byte, 32+len(compressed))
	copy(value, sum[:])
	copy(value[32:], compressed)
	c.pending[k] = value
	c.buffered += len(value)
	if c.buffered >= 512<<10 || len(c.pending) >= 64 {
		c.Flush()
	}
}

func (c *Cache) Flush() {
	if c == nil || len(c.pending) == 0 {
		return
	}
	records := make([]Record, 0, len(c.pending))
	for k, v := range c.pending {
		records = append(records, Record{k, v})
	}
	if err := c.store.Put(records); err != nil {
		c.stats.Errors++
	} else {
		c.stats.Writes += len(records)
	}
	clear(c.pending)
	c.buffered = 0
}
func (c *Cache) Close() error {
	if c == nil || c.store == nil {
		return nil
	}
	c.Flush()
	err := c.store.Close()
	c.store = nil
	return err
}
