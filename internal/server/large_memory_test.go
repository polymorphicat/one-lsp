package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Keep this out of race runs. A full Kafka references request is intentionally
// much larger than an import lookup. The idle sample follows explicit heap
// scavenging, so it is not a prediction of normal daemon RSS immediately on exit.
func TestKafkaReferenceLifetime(t *testing.T) {
	root := os.Getenv("ONE_LSP_TEST_KAFKA")
	if root == "" {
		t.Skip("requires pinned Kafka sources")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ONE_LSP_INDEX_CACHE", t.TempDir())
	t.Setenv("ONE_LSP_CACHE", t.TempDir())
	t.Setenv("GRADLE_USER_HOME", t.TempDir())
	t.Setenv("MAVEN_REPO_LOCAL", t.TempDir())
	from := filepath.Join(root, "core/src/main/scala/kafka/server/ReplicaManager.scala")
	to := filepath.Join(root, "clients/src/main/java/org/apache/kafka/common/TopicPartition.java")
	text, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(text), "\n")
	if len(lines) < 55 || !strings.Contains(lines[54], "TopicPartition") {
		t.Fatal("expected kafka 3.9.0 ReplicaManager")
	}
	cursor := protocol.Position{Line: 54, Character: uint32(strings.Index(lines[54], "TopicPartition"))}
	var pool Pool
	cycle := func() {
		started := time.Now()
		s := session{workspace: workspace{index: jvm.New(), pool: &pool, open: map[string]document{}}}
		defer s.close()
		call := func(method string, arg any) any {
			raw, err := json.Marshal(arg)
			if err != nil {
				t.Fatal(err)
			}
			value, failure := s.dispatch(request{Method: method, Params: raw})
			if failure != nil {
				t.Fatal(failure)
			}
			return value
		}
		call("initialize", map[string]any{"rootUri": fileURI(root), "initializationOptions": map[string]any{"languages": []string{"java", "scala"}, "indexMode": onDemand}})
		call("initialized", nil)
		def := call("textDocument/definition", params{Document: document{URI: fileURI(from)}, Position: cursor}).([]protocol.Location)
		if len(def) != 1 || def[0].URI != fileURI(to) || def[0].Range.Start.Line != 24 || s.manifest.loaded > 5 {
			t.Fatal("bad import lookup", def, s.manifest.loaded)
		}
		direct := s.stats()
		refs := call("textDocument/references", params{Document: document{URI: fileURI(to)}, Position: def[0].Range.Start}).([]protocol.Location)
		if !slices.ContainsFunc(refs, func(r protocol.Location) bool { return r.URI == fileURI(from) && r.Range.Start == cursor }) {
			t.Fatal("lost reverse Scala import")
		}
		full := s.stats()
		if full.Loaded < 5000 || full.Failed != 0 || full.Loaded != full.Discovered {
			t.Fatal("unexpected coverage", full.coverage)
		}
		t.Logf("definition %d files %d bytes, references %d hits %d files %d bytes (%s), %d restored in %s", direct.Loaded, direct.MemoryBytes, len(refs), full.Loaded, full.MemoryBytes, full.MemoryKind, full.Cache.Files.Hits, time.Since(started).Round(time.Millisecond))
		call("shutdown", nil)
	}
	var base, baseRSS uint64
	for i := range 3 {
		cycle()
		if len(pool.files) != 0 {
			t.Fatalf("retained %d file leases", len(pool.files))
		}
		debug.FreeOSMemory()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		t.Logf("after close and GC %d: live Go heap %d bytes, RSS %d bytes", i+1, m.HeapAlloc, residentBytes())
		if i == 0 {
			base = m.HeapAlloc
			baseRSS = residentBytes()
		} else if m.HeapAlloc > base+(8<<20) {
			t.Fatal("post-GC live heap grew by more than 8 MiB")
		} else if baseRSS != 0 && residentBytes() > baseRSS+(64<<20) {
			t.Fatal("post-GC RSS grew by more than 64 MiB")
		}
	}
}
