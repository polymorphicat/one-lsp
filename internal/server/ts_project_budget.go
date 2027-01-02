package server

import (
	"runtime"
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

var tsProjectBusy, tsProjectCollection, tsProjectReclaiming atomic.Bool

type tsProjectBudget struct {
	previous int64
	limit    int64
	baseLive uint64
	changed  bool
}

func tsProjectGoLimit(operator int64, mem ProcessMemory) int64 {
	native := max(mem.Rust, max(mem.RSS, mem.GoManaged)-mem.GoManaged)
	if native >= uint64(tsProjectMemory) {
		return 0
	}
	return min(operator, tsProjectMemory-int64(native))
}

// Estimate space for source, ASTs, symbols and checker state in bytes.
// Keep the headroom strictly below the soft limit, including at equality.
func tsProjectSourceLimit(limit int64, live uint64) int64 {
	if limit <= tsProjectHeadroom || live >= uint64(limit-tsProjectHeadroom) {
		return 0
	}
	return min(tsProjectMaxBytes, (limit-tsProjectHeadroom-int64(live)-1)/26)
}

// Before allocating input strings, rule out work the operator's limit
// cannot accommodate even with an empty heap. The last GC can still count
// a project just released, so measure the live heap at admission time.
func tsProjectReadLimit() int64 {
	return tsProjectSourceLimit(min(debug.SetMemoryLimit(-1), tsProjectMemory), 0)
}

// Reserve space for non-Go allocations and obey any tighter operator limit.
// Go's runtime memory limit is a soft target, not a guarantee about RSS.
func (b *tsProjectBudget) admit(size int) bool {
	mem := processMemory(residentBytes(), rust.LiveBytes())
	b.previous = debug.SetMemoryLimit(-1)
	b.limit = tsProjectGoLimit(b.previous, mem)
	b.baseLive = mem.GoLastLive
	if size <= 0 || int64(size) > tsProjectSourceLimit(b.limit, b.baseLive) {
		return false
	}
	if b.limit < b.previous {
		debug.SetMemoryLimit(b.limit)
		b.changed = true
	}
	return true
}

// The live heap already contains the existing compiler. Charge only the
// increase against current usage. The original baseline also bounds a
// sequence of edits between GC samples. Never change the process limit here.
func (b *tsProjectBudget) allowsUpdate(before, after int) bool {
	if after <= before {
		return true
	}
	mem := processMemory(residentBytes(), rust.LiveBytes())
	limit := tsProjectGoLimit(min(b.limit, debug.SetMemoryLimit(-1)), mem)
	return int64(after) <= tsProjectSourceLimit(limit, b.baseLive) &&
		int64(after-before) <= tsProjectSourceLimit(limit, mem.GoLastLive)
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
	tsProjectReclaiming.Store(true)
	defer tsProjectReclaiming.Store(false)
	tsProjectCollection.Store(false)
	if !tsProjectBusy.CompareAndSwap(false, true) {
		return
	}
	defer tsProjectBusy.Store(false)

	// A single collection can leave parser scratch data in sync.Pool's
	// victim caches until the next cycle. Advance once before the final
	// GC and page release. Only a detached, large project takes this path.
	runtime.GC()
	debug.FreeOSMemory()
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
