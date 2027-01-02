// Package server implements the ordered LSP stdio session. All stdout bytes
// belong to JSON-RPC. Logs are written to stderr.
package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/polymorphicat/one-lsp/internal/deps"
	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rpc"
	"github.com/polymorphicat/one-lsp/internal/rust"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type params struct {
	Formatting       syntax.FormatOptions `json:"options"`
	IncludeMemory    bool                 `json:"includeMemory"`
	BuildOptions     *golang.BuildOptions `json:"goBuild"`
	NewName          string               `json:"newName"`
	PreviousResultID string               `json:"previousResultId"`
	WorkDoneToken    json.RawMessage      `json:"workDoneToken"`
	Capabilities     struct {
		TextDocument struct {
			DocumentSymbol struct {
				Hierarchical bool `json:"hierarchicalDocumentSymbolSupport"`
			} `json:"documentSymbol"`
		} `json:"textDocument"`
		Window struct {
			WorkDoneProgress bool `json:"workDoneProgress"`
		} `json:"window"`
		Workspace struct {
			WorkspaceEdit struct {
				DocumentChanges bool `json:"documentChanges"`
			} `json:"workspaceEdit"`
			Diagnostics struct {
				Refresh bool `json:"refreshSupport"`
			} `json:"diagnostics"`
			CodeLens struct {
				Refresh bool `json:"refreshSupport"`
			} `json:"codeLens"`
		} `json:"workspace"`
	} `json:"capabilities"`
	Options struct {
		Cargo struct {
			AllFeatures bool     `json:"allFeatures"`
			AllTargets  bool     `json:"allTargets"`
			Cfgs        []string `json:"cfgs"`
		} `json:"cargo"`
		Cfg struct {
			SetTest bool `json:"setTest"`
		} `json:"cfg"`
		FallbackFlags      []string            `json:"fallbackFlags"`
		ReferenceCoverage  int                 `json:"referenceCoverageVersion"`
		Revision           string              `json:"snapshotRevision"`
		SnapshotRoot       string              `json:"snapshotRootUri"`
		GitBlobs           blobManifest        `json:"gitBlobs"`
		IndexMode          string              `json:"indexMode"`
		IndexStatusVersion int                 `json:"indexStatusVersion"`
		GoBuild            golang.BuildOptions `json:"goBuild"`
		GoToolchain        golang.Toolchain    `json:"goToolchain"`
		SourceGroups       []string            `json:"sourceDownloadGroups"`
		Languages          []string            `json:"languages"`
		DisableCache       bool                `json:"disableIndexCache"`
		Status             bool                `json:"status"`
		Environment        rpc.Environment     `json:"rpcEnvironment"`
	} `json:"initializationOptions"`
	URI              string `json:"uri"`
	RootURI          string `json:"rootUri"`
	WorkspaceFolders []struct {
		URI string `json:"uri"`
	} `json:"workspaceFolders"`
	Document document `json:"textDocument"`
	Changes  []struct {
		Text string `json:"text"`
	} `json:"contentChanges"`
	Files []struct {
		URI  string `json:"uri"`
		Type int    `json:"type"`
	} `json:"changes"`
	Range     *protocol.Range     `json:"range"`
	Position  protocol.Position   `json:"position"`
	Positions []protocol.Position `json:"positions"`
	Context   struct {
		Only               []string `json:"only"`
		TriggerKind        int      `json:"triggerKind"`
		TriggerCharacter   string   `json:"triggerCharacter"`
		IncludeDeclaration bool     `json:"includeDeclaration"`
	} `json:"context"`
	Query string            `json:"query"`
	Item  protocol.CallItem `json:"item"`
}

type session struct {
	hierarchicalSymbols                                     bool
	betweenBatches                                          func()
	waitForTSBuild                                          func(context.Context, <-chan struct{})
	beforeLongSearch                                        func(string, protocol.Position)
	versionedEdits                                          bool
	refreshDiagnostics, pulledDiagnostics, dirtyDiagnostics bool
	onWork                                                  func(any)
	sources                                                 sourceQueue
	onProgress                                              func(indexProgress)
	pendingRoots                                            []string
	rustOptions                                             rust.Options
	workspace
	initialized, shutdown bool
	refresh               bool
	refreshID             int
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func requestCancelled() *rpcError { return &rpcError{-32800, "requestCancelled"} }

func (s *session) dispatch(req request) (any, *rpcError) {
	if s.shutdown {
		return nil, &rpcError{-32600, "server has shut down"}
	}
	if !s.initialized && req.Method != "initialize" {
		return nil, &rpcError{-32002, "server not initialized"}
	}
	var p params
	if len(req.Params) > 0 && json.Unmarshal(req.Params, &p) != nil {
		return nil, &rpcError{-32602, "invalid params"}
	}
	p.Document.URI = canonical(p.Document.URI)
	switch req.Method {
	case "initialize":
		return s.initialize(p)
	case "shutdown":
		// Drop all roots, overlays, classpaths and indexes even if the client
		// delays the final exit notification.
		s.workspace.close()
		*s = session{shutdown: true}
	case "initialized":
		if s.pendingRoots != nil {
			s.runRoots(s.pendingRoots, s.scan)
			s.pendingRoots = nil
		}
	case "$/cancelRequest", "$/setTrace":
	case "textDocument/didOpen", "textDocument/didChange", "textDocument/didSave", "textDocument/didClose":
		s.changeDocument(req.Method, p)
	case "workspace/didChangeWatchedFiles":
		s.watchedFiles(p)
	case "oneLsp/rescan":
		return s.rescan()
	default:
		return s.query(req, p)
	}
	return nil, nil
}

func readMessage(r *bufio.Reader) ([]byte, error) {
	headers, err := textproto.NewReader(r).ReadMIMEHeader()
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(headers.Get("Content-Length"))
	if err != nil || n < 0 || n > 64<<20 {
		return nil, errors.New("invalid Content-Length")
	}
	body := make([]byte, n)
	_, err = io.ReadFull(r, body)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return body, err
}

func reply(w io.Writer, id json.RawMessage, result any, failure *rpcError) error {
	response := map[string]any{"jsonrpc": "2.0", "id": id}
	if failure != nil {
		response["error"] = failure
	} else {
		response["result"] = result
	}
	data, err := json.Marshal(response)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "Content-Length: %d\r\n\r\n%s", len(data), data)
	return err
}

// Options describes a single client's LSP connection. WatchClient is
// called once for the first initialize frame, before an expensive scan.
type Options struct {
	Pool        *Pool          // ignored by isolated snapshots
	Monitor     *MemoryMonitor // optional, owned by the local service
	Snapshot    bool
	Timeout     time.Duration
	WatchClient func(int)
	fetch       func(context.Context, deps.SourceRequest) error
}

func Run(parent context.Context, in io.Reader, out io.Writer, opts Options) error {
	ctx, stop := context.WithCancel(parent)
	defer stop()
	// Read ahead only a small burst so a definition behind a reference
	// can be reached at the next compiler checkpoint. Keep snapshots ordered.
	capacity := maxDeferredReferences
	if opts.Snapshot {
		capacity = 0
	}
	messages := make(chan incoming, capacity)
	go readRequests(ctx, in, messages, opts.WatchClient, opts.Snapshot)
	if opts.Snapshot {
		return serveSnapshot(ctx, messages, out, opts.Timeout, opts.Monitor)
	}
	if opts.fetch == nil {
		opts.fetch = func(ctx context.Context, a deps.SourceRequest) error { return a.Fetch(ctx) }
	}
	return serveWorkspace(ctx, messages, out, opts)
}

func Serve(in io.Reader, out io.Writer) error {
	return Run(context.Background(), in, out, Options{})
}

type incoming struct {
	taken   chan struct{}
	ctx     context.Context
	done    func()
	req     request
	err     error
	invalid bool
}

// Reading the next frame must not delay a finished download. Parsing and
// workspace mutations stay ordered on the session loop.
func readRequests(ctx context.Context, in io.Reader, messages chan<- incoming, watch func(int), snapshot bool) {
	var active sync.Map
	reader := bufio.NewReader(in)
	for {
		data, err := readMessage(reader)
		frame := incoming{err: err}
		// One large frame can be up to 64 MiB. Do not queue a second
		// until the session worker has taken the first one.
		if cap(messages) != 0 && len(data) > maxDeferredFrameSize {
			frame.taken = make(chan struct{})
		}
		frame.invalid = err == nil && json.Unmarshal(data, &frame.req) != nil
		if watch != nil && !frame.invalid && frame.req.Method == "initialize" {
			var p struct {
				ProcessID int32 `json:"processId"`
			}
			_ = json.Unmarshal(frame.req.Params, &p)
			watch(int(p.ProcessID))
			watch = nil
		}
		// Cancel disk expansion directly on the reader. The ordered worker may
		// still be between files and unable to dispatch $/cancelRequest.
		if !snapshot && !frame.invalid && err == nil {
			if frame.req.Method == "$/cancelRequest" {
				var p struct{ ID json.RawMessage }
				if json.Unmarshal(frame.req.Params, &p) == nil {
					if v, ok := active.Load(string(p.ID)); ok {
						v.(context.CancelFunc)()
					}
				}
			} else if frame.req.ID != nil && frame.req.Method != "" && frame.req.Method != "initialize" && frame.req.Method != "shutdown" {
				key := string(frame.req.ID)
				child, cancel := context.WithCancel(ctx)
				active.Store(key, cancel)
				frame.ctx = child
				frame.done = func() { active.Delete(key); cancel() }
			}
		}
		select {
		case messages <- frame:
		case <-ctx.Done():
			return
		}
		if frame.taken != nil {
			select {
			case <-frame.taken:
			case <-ctx.Done():
				return
			}
		}
		if err != nil || !frame.invalid && frame.req.Method == "exit" {
			return
		}
	}
}

func serveWorkspace(ctx context.Context, messages <-chan incoming, out io.Writer, opts Options) error {
	s := session{workspace: workspace{ctx: ctx, pool: opts.Pool, index: jvm.New(), open: map[string]document{}}}
	defer s.workspace.close()
	var progressErr error
	inbox := interactiveReads{messages: messages}
	answer := func(f incoming) {
		result, failure := s.executeFrame(f, opts.Monitor)
		if progressErr == nil {
			progressErr = reply(out, f.req.ID, result, failure)
		}
	}
	s.betweenBatches = func() {
		for progressErr == nil && s.ctx.Err() == nil {
			f, ok := inbox.next(&s)
			if !ok {
				return
			}
			answer(f)
		}
	}
	s.waitForTSBuild = func(ctx context.Context, done <-chan struct{}) {
		if progressErr == nil {
			inbox.waitForTSBuild(ctx, &s, done, func(f incoming) bool {
				answer(f)
				return progressErr == nil
			})
		}
	}
	s.beforeLongSearch = func(uri string, at protocol.Position) {
		if progressErr == nil && s.ctx.Err() == nil && !inbox.yielding && len(inbox.references) != 0 {
			inbox.yieldShortReads(&s, s.scriptReadCost(uri, at), answer)
		}
	}
	s.onProgress = func(p indexProgress) {
		if progressErr == nil {
			progressErr = sendProgress(out, p)
		}
	}
	s.onWork = func(p any) {
		if progressErr == nil {
			progressErr = sendNotification(out, "$/progress", p)
		}
	}
	s.sources.fetch = opts.fetch
	defer func() {
		if s.sources.cancel != nil {
			s.sources.cancel()
		}
	}()
	var refresh *time.Timer
	var tick <-chan time.Time
	defer func() {
		if refresh != nil {
			refresh.Stop()
		}
	}()
	for {
		var frame incoming
		if queued, ok := inbox.queued(); ok {
			// A busy queue of unrelated requests must not pin an idle project.
			select {
			case <-s.manifest.tsProjectExpiry():
				s.manifest.releaseTSProject()
			default:
			}
			if ctx.Err() != nil {
				return nil
			}
			frame = queued
		} else {
			select {
			case <-ctx.Done():
				return nil
			case <-s.manifest.tsProjectExpiry():
				s.manifest.releaseTSProject()
				continue
			case <-s.rust.PendingClose():
				s.rust.Close()
				continue
			case <-tick:
				tick = nil
				if !s.shutdown {
					s.refreshID++
					msg := fmt.Sprintf(`{"jsonrpc":"2.0","id":"one-lsp-diag-%d","method":"workspace/diagnostic/refresh"}`, s.refreshID)
					if _, err := fmt.Fprintf(out, "Content-Length: %d\r\n\r\n%s", len(msg), msg); err != nil {
						return err
					}
				}
				continue
			case err := <-s.sources.done:
				if err := s.finishDownload(out, err); err != nil {
					return err
				}
				if progressErr != nil {
					return progressErr
				}
				continue
			case frame = <-messages:
				if frame.req.Method == "workspace/symbol" {
					frame = inbox.beforeWorkspaceSearch(&s, frame)
				}
			}
		}
		if frame.taken != nil {
			close(frame.taken)
		}
		if frame.err == io.EOF {
			return nil
		}
		if frame.err != nil {
			return frame.err
		}
		req := frame.req
		if frame.invalid {
			if err := reply(out, nil, nil, &rpcError{-32700, "parse error"}); err != nil {
				return err
			}
			continue
		}
		if req.Method == "exit" {
			if !s.shutdown {
				return errors.New("exit before shutdown")
			}
			return nil
		}
		// A refresh response carries an id but no method. It needs no reply.
		if req.Method == "" && (strings.HasPrefix(string(req.ID), `"one-lsp-lens-`) || strings.HasPrefix(string(req.ID), `"one-lsp-diag-`)) {
			continue
		}
		if req.Method == "$/cancelRequest" && len(s.sources.jobs) > 0 {
			var cancel struct{ ID json.RawMessage }
			if json.Unmarshal(req.Params, &cancel) == nil {
				if err := s.cancelDownload(out, cancel.ID); err != nil {
					return err
				}
			}
			continue
		}
		if req.Method == "shutdown" && s.sources.cancel != nil {
			s.sources.cancel()
			s.sources.done = nil
			for _, job := range s.sources.jobs {
				for _, query := range job.queries {
					if err := reply(out, query.id, nil, requestCancelled()); err != nil {
						return err
					}
				}
			}
			s.sources.jobs = nil
		}
		current := s.graph.Current()
		inbox.remaining = maxInterleavedDefinitions
		result, failure := s.executeFrame(frame, opts.Monitor)
		// Coalesce refreshes. No background worker may read a mutable package
		// graph or publish a stale diagnostic after an edit or disconnect.
		if s.dirtyDiagnostics && s.refreshDiagnostics && s.pulledDiagnostics {
			if refresh == nil {
				refresh = time.NewTimer(150 * time.Millisecond)
			} else {
				refresh.Reset(150 * time.Millisecond)
			}
			tick = refresh.C
		}
		s.dirtyDiagnostics = false
		if progressErr != nil {
			return progressErr
		}
		if _, pending := result.(pendingDefinition); pending {
			continue
		}
		if current && s.refresh && !s.graph.Current() {
			s.refreshID++
			msg := fmt.Sprintf(`{"jsonrpc":"2.0","id":"one-lsp-lens-%d","method":"workspace/codeLens/refresh"}`, s.refreshID)
			if _, err := fmt.Fprintf(out, "Content-Length: %d\r\n\r\n%s", len(msg), msg); err != nil {
				return err
			}
		}
		if req.ID != nil {
			if err := reply(out, req.ID, result, failure); err != nil {
				return err
			}
		}
	}
}
