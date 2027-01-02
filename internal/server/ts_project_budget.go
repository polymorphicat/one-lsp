package server

import (
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/polymorphicat/one-lsp/internal/rust"
)

// A single process-wide reservation covers construction, reuse and edits.
// There is no queue of heavyweight builds. A busy session keeps using the
// ordinary batched checker instead of borrowing another client's program.
const (
	tsProjectMemory   int64 = 2 << 30
	tsProjectHeadroom       = 192 << 20
	tsProjectIdle           = 15 * time.Second
)

var tsProjectBusy, tsProjectCollection atomic.Bool

type tsProjectBudget struct {
	previous int64
	limit    int64
	changed  bool
}

// Reserve space for non-Go allocations and obey any tighter operator limit.
// Go's runtime memory limit is a soft target, not a guarantee about RSS.
func (b *tsProjectBudget) admit(size int) bool {
	mem := processMemory(residentBytes(), rust.LiveBytes())
	native := max(mem.Rust, max(mem.RSS, mem.GoManaged)-mem.GoManaged)
	if native >= uint64(tsProjectMemory) {
		return false
	}
	b.previous = debug.SetMemoryLimit(-1)
	b.limit = min(b.previous, tsProjectMemory-int64(native))
	// Source bytes underestimate the AST, symbol tables and checker state.
	if int64(mem.GoLastLive)+int64(size)*26+tsProjectHeadroom >= b.limit {
		return false
	}
	if b.limit < b.previous {
		debug.SetMemoryLimit(b.limit)
		b.changed = true
	}
	return true
}

func (b *tsProjectBudget) release(large bool) {
	if b.changed && debug.SetMemoryLimit(-1) == b.limit {
		debug.SetMemoryLimit(b.previous)
	}
	tsProjectBusy.Store(false)
	if large && tsProjectCollection.CompareAndSwap(false, true) {
		// No future allocation is guaranteed after an idle timeout or a client
		// disconnect. Coalesce rapid invalidations and keep the session loop free.
		// The callback captures neither the session nor the detached program.
		time.AfterFunc(time.Second, collectTSProject)
	}
}

func collectTSProject() {
	tsProjectCollection.Store(false)
	if tsProjectBusy.CompareAndSwap(false, true) {
		debug.FreeOSMemory()
		tsProjectBusy.Store(false)
	}
}

// Some clients navigate many different symbols without a references request.
// Admit a larger project only after repeated, expensive definition misses in
// the same config. Opening files, edits and cached reads do not add demand.
type tsDefinitionDemand struct {
	config string
	since  time.Time
	inputs int
}

func (d *tsDefinitionDemand) ready(config string) bool {
	if d.config != config || time.Since(d.since) > tsProjectIdle {
		*d = tsDefinitionDemand{config: config, since: time.Now()}
	}
	if d.inputs < 2*tsFileLimit {
		return false
	}
	*d = tsDefinitionDemand{}
	return true
}

func (v *typeView) recordTSDefinition(in *tsInput) {
	d := &v.manifest.tsDemand
	if d.config == in.config && in.ctx.Err() == nil && len(in.loaded) >= tsFileLimit/4 && !tsProjectBusy.Load() {
		d.inputs += len(in.loaded)
	}
}
