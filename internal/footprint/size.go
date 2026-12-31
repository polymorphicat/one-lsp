// Package footprint estimates the payload retained by indexes. These counts
// describe data structures, not allocator accounting or process RSS. We use
// sizeof for fixed layouts, capacity for slice storage and lengths for text.
// Map entries exclude bucket slack. Shared backing strings can be counted twice.
package footprint

import "unsafe"

type Usage struct {
	Files int    `json:"files"`
	Bytes uint64 `json:"estimatedBytes"`
}

func Size[T any]() uint64 {
	var v T
	return uint64(unsafe.Sizeof(v))
}

func Slice[T any](s []T) uint64 { return uint64(cap(s)) * Size[T]() }

func Entries[K comparable, V any](m map[K]V) uint64 {
	return uint64(len(m)) * (Size[K]() + Size[V]())
}

func Strings(ss []string) uint64 {
	n := Slice(ss)
	for _, s := range ss {
		n += uint64(len(s))
	}
	return n
}
