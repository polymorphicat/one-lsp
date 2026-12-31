package indexcache

import (
	"encoding/binary"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rpc"
)

// A compact length-prefixed wire format keeps per-file records independent.
// Bump the corresponding key namespace when a layout or parser changes.
type Encoder struct {
	data    []byte
	invalid bool
}
type Decoder struct {
	data    []byte
	invalid bool
}

func (e *Encoder) Reject() { e.invalid = true }
func (d *Decoder) Reject() { d.invalid = true }
func (e *Encoder) Uint(v uint64) {
	if len(e.data) <= MaxRecord {
		e.data = binary.AppendUvarint(e.data, v)
	}
}
func (d *Decoder) Uint() uint64 {
	v, n := binary.Uvarint(d.data)
	if n <= 0 {
		d.Reject()
		return 0
	}
	d.data = d.data[n:]
	return v
}
func (e *Encoder) Int(v int) {
	if len(e.data) <= MaxRecord {
		e.data = binary.AppendVarint(e.data, int64(v))
	}
}
func (d *Decoder) Int() int {
	v, n := binary.Varint(d.data)
	if n <= 0 || int64(int(v)) != v {
		d.Reject()
		return 0
	}
	d.data = d.data[n:]
	return int(v)
}
func (e *Encoder) Bool(b bool) {
	if b {
		e.Uint(1)
	} else {
		e.Uint(0)
	}
}
func (d *Decoder) Bool() bool {
	v := d.Uint()
	if v > 1 {
		d.Reject()
	}
	return v == 1
}
func (e *Encoder) Count(n int) { e.Uint(uint64(n)) }

// Count checks lengths against bytes still available before allocating.
func (d *Decoder) Count(minBytes int) int {
	n := d.Uint()
	if n > uint64(len(d.data)/minBytes) {
		d.Reject()
		return 0
	}
	return int(n)
}
func (e *Encoder) Text(v string) {
	e.Count(len(v))
	if len(e.data)+len(v) > MaxRecord {
		e.Reject()
		return
	}
	e.data = append(e.data, v...)
}
func (d *Decoder) Text() string {
	n := d.Count(1)
	v := string(d.data[:n])
	d.data = d.data[n:]
	return v
}
func (e *Encoder) Strings(values []string) {
	e.Count(len(values))
	for _, v := range values {
		e.Text(v)
	}
}
func (d *Decoder) Strings() []string {
	n := d.Count(1)
	if n == 0 {
		return nil
	}
	values := make([]string, n)
	for i := range values {
		values[i] = d.Text()
	}
	return values
}
func (e *Encoder) Range(r protocol.Range) {
	e.Uint(uint64(r.Start.Line))
	e.Uint(uint64(r.Start.Character))
	e.Uint(uint64(r.End.Line))
	e.Uint(uint64(r.End.Character))
}
func (d *Decoder) Range() protocol.Range {
	return protocol.Range{Start: protocol.Position{Line: uint32(d.Uint()), Character: uint32(d.Uint())}, End: protocol.Position{Line: uint32(d.Uint()), Character: uint32(d.Uint())}}
}
func (e *Encoder) Notes(notes []rpc.Note) {
	e.Count(len(notes))
	for _, n := range notes {
		e.Range(n.Range)
		e.Uint(uint64(n.Next))
		e.Text(n.Text)
	}
}
func (d *Decoder) Notes() []rpc.Note {
	count := d.Count(6)
	if count == 0 {
		return nil
	}
	notes := make([]rpc.Note, count)
	for i := range notes {
		notes[i] = rpc.Note{Range: d.Range(), Next: uint32(d.Uint()), Text: d.Text()}
	}
	return notes
}
