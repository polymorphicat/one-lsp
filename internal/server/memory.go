package server

import (
	"runtime/metrics"
	"sync"
	"sync/atomic"
	"time"

	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

// Only immutable, saved file scans are counted here. MultiSession is a subset,
// never an additional allocation. Type graphs, overlays and read-only snapshots
// are private to a session and are not in the pool.
type ScanMemory struct {
	Go           footprint.Usage `json:"go"`
	JVM          footprint.Usage `json:"jvm"`
	Lexical      footprint.Usage `json:"lexical"`
	MultiSession footprint.Usage `json:"multiSession"`
}

// Pool.mu protects publication of the three handles and all counters.
// A lease can exist before its parse has finished.
func (m *ScanMemory) adjust(f *scan, shared bool, delta int) {
	u, n := &m.Go, f.goFile.EstimatedBytes()
	if n == 0 {
		u, n = &m.JVM, f.jvmFile.EstimatedBytes()
	}
	if n == 0 {
		u, n = &m.Lexical, f.syntaxFile.EstimatedBytes()
	}
	if n == 0 {
		return
	}
	if shared {
		u = &m.MultiSession
	}
	u.Files += delta
	if delta > 0 {
		u.Bytes += n
	} else {
		u.Bytes -= n
	}
}

func (m *ScanMemory) add(f *scan) {
	m.adjust(f, false, 1)
	if f.refs > 1 {
		m.adjust(f, true, 1)
	}
}

// Enable once per window, including already resident scans. The timer never
// walks files, sessions or language graphs.
func (p *Pool) measureScans(enable bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.memory = nil
	if enable {
		p.memory = &ScanMemory{}
		for _, f := range p.files {
			p.memory.add(f)
		}
	}
}

type ProcessMemory struct {
	RSS          uint64 `json:"rssBytes,omitempty"`
	GoObjects    uint64 `json:"goObjectsBytes"`
	GoLastLive   uint64 `json:"goLastGCLiveBytes"`
	GoUnused     uint64 `json:"goHeapUnusedBytes"`
	GoFree       uint64 `json:"goHeapFreeBytes"`
	GoReleased   uint64 `json:"goReleasedBytes"`
	GoStacks     uint64 `json:"goStacksBytes"`
	GoManaged    uint64 `json:"goManagedBytes"`
	GoAlloc      uint64 `json:"goCumulativeAllocBytes"`
	GCCycles     uint64 `json:"gcCycles"`
	Rust         uint64 `json:"rustHeapBytes"`
	TSReclaiming bool   `json:"typescriptReclaiming,omitempty"`
}

// GoManaged approximates memory still held by the Go runtime. It includes
// stacks and metadata, and is neither RSS nor a measure of native allocations.
func processMemory(rss, rustBytes uint64) ProcessMemory {
	// Read before sampling so a collection that finishes during the read
	// cannot be mistaken for a completed post-release observation.
	reclaiming := tsProjectCollection.Load() || tsProjectReclaiming.Load()
	s := [...]metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/gc/heap/live:bytes"},
		{Name: "/memory/classes/heap/unused:bytes"},
		{Name: "/memory/classes/heap/free:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
		{Name: "/memory/classes/heap/stacks:bytes"},
		{Name: "/memory/classes/total:bytes"},
		{Name: "/gc/heap/allocs:bytes"},
		{Name: "/gc/cycles/total:gc-cycles"},
	}
	metrics.Read(s[:])
	return ProcessMemory{
		RSS: rss, Rust: rustBytes, TSReclaiming: reclaiming,
		GoObjects: s[0].Value.Uint64(), GoLastLive: s[1].Value.Uint64(),
		GoUnused: s[2].Value.Uint64(), GoFree: s[3].Value.Uint64(),
		GoReleased: s[4].Value.Uint64(), GoStacks: s[5].Value.Uint64(),
		GoManaged: s[6].Value.Uint64() - s[4].Value.Uint64(),
		GoAlloc:   s[7].Value.Uint64(), GCCycles: s[8].Value.Uint64(),
	}
}

// Fixed labels only. Never retain a request, arbitrary method, URI or query.
var activities = [...]string{"index", "definition", "references", "diagnostic", "edit", "other"}

func activity(method string) int {
	switch method {
	case "initialize", "initialized", "oneLsp/rescan", "workspace/didChangeWatchedFiles":
		return 0
	case "textDocument/definition", "textDocument/declaration", "textDocument/typeDefinition", "textDocument/implementation":
		return 1
	case "textDocument/references", "oneLsp/referencesWithCoverage":
		return 2
	case "textDocument/diagnostic":
		return 3
	case "textDocument/didOpen", "textDocument/didClose", "textDocument/didChange", "textDocument/didSave":
		return 4
	default:
		return 5
	}
}

type memorySample struct {
	ProcessMemory
	ElapsedMS int64            `json:"elapsedMs"`
	Scans     *ScanMemory      `json:"workspaceScans,omitempty"`
	Active    map[string]int32 `json:"activeRequests,omitempty"`
}

type MemoryReport struct {
	Enabled        bool          `json:"enabled"`
	IntervalMS     int64         `json:"intervalMs"`
	IdleIntervalMS int64         `json:"idleIntervalMs"`
	Samples        uint64        `json:"samples"`
	Current        memorySample  `json:"current"`
	Peak           *memorySample `json:"peak,omitempty"`
	ActivePeak     *memorySample `json:"activePeak,omitempty"`
}

type observation struct {
	start  time.Time
	stop   chan struct{}
	done   chan struct{}
	idle   atomic.Bool
	wake   chan struct{}
	active [len(activities)]atomic.Int32
}

// The control loop owns the monitor. Requests never wait on the sampler.
// A late completion updates its original window, never the replacement.
type MemoryMonitor struct {
	Pool    *Pool
	control sync.Mutex
	window  atomic.Pointer[observation]
	mu      sync.Mutex
	report  MemoryReport
}

func (m *MemoryMonitor) begin(method string) *atomic.Int32 {
	if m == nil {
		return nil
	}
	w := m.window.Load()
	if w == nil {
		return nil
	}
	counter := &w.active[activity(method)]
	counter.Add(1)
	if w.idle.Load() && w.idle.CompareAndSwap(true, false) {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
	return counter
}

func (m *MemoryMonitor) sample(w *observation) MemoryReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := memorySample{ProcessMemory: processMemory(residentBytes(), rust.LiveBytes())}
	if w == nil {
		return MemoryReport{Current: s, Samples: 1}
	}
	s.ElapsedMS = time.Since(w.start).Milliseconds()
	m.Pool.mu.Lock()
	scans := *m.Pool.memory
	s.Scans = &scans
	m.Pool.mu.Unlock()
	for i := range w.active {
		if n := w.active[i].Load(); n > 0 {
			if s.Active == nil {
				s.Active = make(map[string]int32)
			}
			s.Active[activities[i]] = n
		}
	}
	r := &m.report
	r.Samples++
	r.Current = s
	if s.RSS != 0 && (r.Peak == nil || s.RSS > r.Peak.RSS) {
		r.Peak = &s
	}
	// RSS can keep rising after a disconnect while the runtime has yet to
	// return pages. Preserve a separate high-water sample during actual work.
	if len(s.Active) > 0 && s.RSS != 0 && (r.ActivePeak == nil || s.RSS > r.ActivePeak.RSS) {
		r.ActivePeak = &s
	}
	return *r
}

const (
	memoryInterval     = 500 * time.Millisecond
	idleMemoryInterval = 30 * time.Second
)

// Keep watching for deferred reclamation at low frequency during idle time.
// Mark the transition before reading counters so a concurrent short request
// either appears in the sample or queues a wake-up.
func (m *MemoryMonitor) run(w *observation) {
	defer close(w.done)
	timer := time.NewTimer(memoryInterval)
	defer timer.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-w.wake:
			timer.Reset(memoryInterval)
		case <-timer.C:
			w.idle.Store(true)
			if len(m.sample(w).Current.Active) == 0 {
				timer.Reset(idleMemoryInterval)
			} else {
				w.idle.Store(false)
				timer.Reset(memoryInterval)
			}
		}
	}
}

// Read performs a one-shot read when the sampler is off.
func (m *MemoryMonitor) Read() MemoryReport {
	m.control.Lock()
	defer m.control.Unlock()
	return m.sample(m.window.Load())
}

func (m *MemoryMonitor) Start() MemoryReport {
	m.control.Lock()
	defer m.control.Unlock()
	if w := m.window.Load(); w != nil {
		return m.sample(w)
	}
	m.Pool.measureScans(true)
	w := &observation{start: time.Now(), stop: make(chan struct{}), done: make(chan struct{}), wake: make(chan struct{}, 1)}
	m.report = MemoryReport{Enabled: true, IntervalMS: memoryInterval.Milliseconds(), IdleIntervalMS: idleMemoryInterval.Milliseconds()}
	m.window.Store(w)
	first := m.sample(w)
	go m.run(w)
	return first
}

func (m *MemoryMonitor) Stop() MemoryReport {
	m.control.Lock()
	defer m.control.Unlock()
	w := m.window.Swap(nil)
	if w == nil {
		return m.sample(nil)
	}
	close(w.stop)
	<-w.done
	last := m.sample(w)
	last.Enabled = false
	m.Pool.measureScans(false)
	m.report = MemoryReport{}
	return last
}
