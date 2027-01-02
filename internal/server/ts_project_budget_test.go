package server

import (
	"fmt"
	"runtime/debug"
	"sync/atomic"
	"testing"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
)

func TestTSProjectSourceBudget(t *testing.T) {
	const live = 128 << 20
	const source = 61 << 20
	const exact = tsProjectHeadroom + live + 26*source
	if got := tsProjectSourceLimit(exact, live); got != source-1 {
		t.Fatalf("expected a strict bound, got %d", got)
	}
	if got := tsProjectSourceLimit(exact+1, live); got != source {
		t.Fatalf("lost space when rounding the estimate, got %d", got)
	}
	mem := ProcessMemory{RSS: 512 << 20, GoManaged: 448 << 20, GoLastLive: live}
	if got := tsProjectSourceLimit(tsProjectGoLimit(tsProjectMemory, mem), mem.GoLastLive); got < source {
		t.Fatalf("rejected a project within the process budget, allowance=%d", got)
	}
	if tsProjectSourceLimit(tsProjectMemory, 0) != tsProjectMaxBytes ||
		tsProjectSourceLimit(tsProjectHeadroom, 0) != 0 || tsProjectSourceLimit(tsProjectHeadroom+live, live) != 0 {
		t.Fatal("incorrect source or headroom cap")
	}
}

func TestTSProjectReadBudget(t *testing.T) {
	const config = "/root/tsconfig.json"
	names := map[string]string{config: ""}
	for i := range tsProjectMinCallers {
		names[fmt.Sprintf("/root/caller%d.ts", i)] = ""
	}
	files := tsbridge.NewFileSet(names)
	in := &tsInput{ctx: t.Context(), config: config, files: files}
	m := newManifest(onDemand)
	m.tsEditor = &tsEditor{files: files}
	var reads atomic.Int32
	v := typeView{manifest: m, projectReader: func() tsProjectReader {
		return func(*tsProjectInput, bool) []byte {
			reads.Add(1)
			return []byte("export {}")
		}
	}}
	old := debug.SetMemoryLimit(96 << 20)
	defer debug.SetMemoryLimit(old)
	if v.buildTSProject(in, "") != nil || reads.Load() != 0 || tsProjectBusy.Load() {
		t.Fatalf("an impossible budget started a scan or left a reservation, reads=%d", reads.Load())
	}
	// The first file exceeds the available source budget. Only reads
	// already in flight may finish.
	debug.SetMemoryLimit(tsProjectHeadroom + 26*4 + 1)
	if v.buildTSProject(in, "") != nil || reads.Load() < 1 || reads.Load() > 4 || tsProjectBusy.Load() {
		t.Fatalf("did not stop at the input limit, reads=%d", reads.Load())
	}
}

func TestTSProjectGrowthBudget(t *testing.T) {
	const limit = tsProjectHeadroom + 26*(2<<20)
	old := debug.SetMemoryLimit(limit)
	defer debug.SetMemoryLimit(old)
	// The operator lowered the limit after admission. Even a small edit
	// must respect the new total, with no change to restoration state.
	b := tsProjectBudget{limit: tsProjectMemory, previous: old, changed: true}
	before := b
	if b.allowsUpdate((2<<20)-1, 2<<20) || !b.allowsUpdate(2<<20, 1<<20) {
		t.Fatal("unexpected growth or shrink decision")
	}
	if b != before || debug.SetMemoryLimit(-1) != limit {
		t.Fatal("rechecking growth rewrote the operator limit or reservation")
	}
}

func TestTSProjectIdleSweep(t *testing.T) {
	if tsProjectBusy.Load() || tsProjectReclaiming.Load() {
		t.Fatal("unexpected active project")
	}
	tsProjectCollection.Store(true)
	if !processMemory(0, 0).TSReclaiming {
		t.Fatal("pending collection hidden")
	}
	before := processMemory(0, 0)
	collectTSProject()
	after := processMemory(0, 0)
	if after.TSReclaiming || tsProjectBusy.Load() || after.GCCycles < before.GCCycles+2 {
		t.Fatalf("incomplete reclamation: before=%+v after=%+v", before, after)
	}

	tsProjectBusy.Store(true)
	defer tsProjectBusy.Store(false)
	tsProjectCollection.Store(true)
	collectTSProject()
	if !tsProjectBusy.Load() || processMemory(0, 0).TSReclaiming {
		t.Fatal("a delayed sweep interfered with another active project")
	}
}
