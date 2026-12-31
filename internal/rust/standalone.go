//go:build !rust_analyzer

package rust

const Available = false

func matchTarget(string) (bool, bool) { return false, false }

type database struct{}

func create([]byte) database         { return database{} }
func (database) active() bool        { return false }
func (database) query([]byte) []byte { return nil }
func (database) close()              {}

func LiveBytes() uint64 { return 0 }
