//go:build !linux && !windows && (!darwin || !cgo)

package server

func residentBytes() uint64 { return 0 }
