package indexcache

import (
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/golang/snappy"
)

type memoryStore map[Key][]byte

func (m memoryStore) Get(k Key) ([]byte, error) { return m[k], nil }
func (m memoryStore) Put(batch []Record) error {
	if m == nil {
		return errors.New("offline")
	}
	for _, r := range batch {
		m[r.Key] = r.Value
	}
	return nil
}
func (m memoryStore) Close() error { return nil }

func TestStoreBoundary(t *testing.T) {
	m := memoryStore{}
	c := New(m)
	content := sha256.Sum256([]byte("same"))
	k := For("a", content)
	save := func(e *Encoder) { e.Text("标识符"); e.Int(-1) }
	c.Save(k, save)
	load := func(d *Decoder) {
		if d.Text() != "标识符" || d.Int() != -1 {
			d.Reject()
		}
	}
	if !c.Load(Source, k, load) || len(m) != 0 {
		t.Fatal("staged hit")
	}
	c.Flush()
	if len(m) != 1 || c.Stats().Writes != 1 {
		t.Fatal(c.Stats())
	}
	c = New(m)
	if !c.Load(Source, k, load) || c.Load(Source, For("b", content), load) {
		t.Fatal(c.Stats())
	}
	if c.Load(Source, k, func(d *Decoder) { d.Text() }) {
		t.Fatal("accepted trailing bytes")
	}
	m[k][len(m[k])-1] ^= 1
	if c.Load(Source, k, load) || c.Stats().Errors != 2 {
		t.Fatal(c.Stats())
	}
	c.Save(k, save)
	c.Flush()
	if !c.Load(Source, k, load) {
		t.Fatal("replacement missed")
	}
	broken := New(memoryStore(nil))
	broken.Save(k, save)
	broken.Flush()
	if broken.Stats().Errors != 1 || broken.Stats().Writes != 0 {
		t.Fatal(broken.Stats())
	}
}

func TestRejectMalformedValues(t *testing.T) {
	key := Key{9}
	for _, raw := range [][]byte{{0xff}, {0x10, 'x'}, {0xff, 0xff, 0xff, 0xff, 0x0f}} {
		b := snappy.Encode(nil, raw)
		sum := checksum(key, b)
		c := New(memoryStore{key: append(sum[:], b...)})
		if c.Load(Source, key, func(d *Decoder) { d.Text() }) {
			t.Fatal(raw)
		}
	}
}
