package server

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func tsWaiterSession() *session {
	const uri = "file:///main.ts"
	return &session{workspace: workspace{open: map[string]document{uri: {URI: uri}}}}
}

func tsWaiterFrame(id int, method string) incoming {
	return incoming{req: request{
		ID: json.RawMessage(fmt.Sprint(id)), Method: "textDocument/" + method,
		Params: json.RawMessage(`{"textDocument":{"uri":"file:///main.ts"},"position":{"line":0,"character":1}}`),
	}}
}

func TestTSBuildWaiterDelayedDefinitions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	frames := make(chan incoming)
	q := interactiveReads{messages: frames, remaining: 2}
	s := tsWaiterSession()
	building := make(chan struct{})
	finish := make(chan struct{})
	answered := make(chan string, 2)
	returned := make(chan struct{})
	s.waitForTSBuild = func(ctx context.Context, done <-chan struct{}) {
		q.waitForTSBuild(ctx, s, done, func(f incoming) bool {
			answered <- string(f.req.ID)
			return true
		})
	}
	v := s.typeView()
	go func() {
		defer close(returned)
		v.joinTSBuild(ctx, func() {
			close(building)
			select {
			case <-finish:
			case <-ctx.Done():
			}
		})
	}()
	select {
	case <-building:
	case <-ctx.Done():
		t.Fatal("worker did not start")
	}
	// No input was queued at launch. A later definition may pass the
	// reference, which must remain queued for the normal session loop.
	for _, f := range []incoming{tsWaiterFrame(1, "references"), tsWaiterFrame(2, "definition")} {
		select {
		case frames <- f:
		case <-ctx.Done():
			t.Fatal("late frame remained blocked behind compiler")
		}
	}
	select {
	case id := <-answered:
		if id != "2" {
			t.Fatalf("ran request %s during compiler wait", id)
		}
	case <-ctx.Done():
		t.Fatal("late definition was not answered")
	}
	close(finish)
	select {
	case <-returned:
	case <-ctx.Done():
		t.Fatal("empty inbox kept a completed build waiting")
	}
	if f, ok := q.queued(); !ok || string(f.req.ID) != "1" || q.remaining != 1 || q.waiting {
		t.Fatal("lost deferred reference or turn accounting")
	}
}

func TestTSBuildWaiterFIFOAndLimits(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s := tsWaiterSession()
	for _, n := range []int{2, maxDeferredReferences} {
		ch := make(chan incoming, n+3)
		q := interactiveReads{messages: ch, remaining: maxInterleavedDefinitions}
		ch <- tsWaiterFrame(1, "definition")
		for i := range n {
			ch <- tsWaiterFrame(i+2, "references")
		}
		last := tsWaiterFrame(n+2, "didChange")
		if n == maxDeferredReferences {
			last = tsWaiterFrame(n+2, "references")
		}
		ch <- last
		ch <- tsWaiterFrame(n+3, "definition")
		done := make(chan struct{})
		var answered []string
		q.waitForTSBuild(ctx, s, done, func(f incoming) bool {
			answered = append(answered, string(f.req.ID))
			if _, ok := q.next(s); ok {
				t.Fatal("nested read consumed a frame")
			}
			q.waitForTSBuild(ctx, s, done, func(incoming) bool {
				t.Fatal("nested wait serviced another request")
				return false
			})
			return true
		})
		if ctx.Err() != nil || fmt.Sprint(answered) != "[1]" || q.pending == nil || len(ch) != 1 || q.remaining != maxInterleavedDefinitions-1 {
			t.Fatalf("crossed barrier with %d references, answered %v", n, answered)
		}
		for i := range n + 1 {
			got, ok := q.queued()
			if !ok || string(got.req.ID) != fmt.Sprint(i+2) {
				t.Fatalf("deferred frame %d out of order", i)
			}
		}
	}
	ch := make(chan incoming, maxInterleavedDefinitions+1)
	for i := range cap(ch) {
		ch <- tsWaiterFrame(i+1, "definition")
	}
	q := interactiveReads{messages: ch, remaining: maxInterleavedDefinitions}
	if _, ok := q.next(s); !ok {
		t.Fatal("no initial definition")
	}
	count := 0
	q.waitForTSBuild(ctx, s, make(chan struct{}), func(f incoming) bool {
		count++
		if string(f.req.ID) != fmt.Sprint(count+1) {
			t.Fatal("definitions reordered")
		}
		return true
	})
	if ctx.Err() != nil || len(ch) != 1 || count != maxInterleavedDefinitions-1 || q.remaining != 0 {
		t.Fatal("delayed reads did not share the immediate turn budget")
	}
}

func TestTSBuildWaiterDoesNotConsumeInbox(t *testing.T) {
	for _, mode := range []string{"ready", "cancelled", "secondary"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			s := tsWaiterSession()
			ch := make(chan incoming, 1)
			ch <- tsWaiterFrame(1, "definition")
			q := interactiveReads{messages: ch, remaining: 1, yielding: mode == "secondary"}
			done := make(chan struct{})
			switch mode {
			case "ready":
				close(done)
			case "cancelled":
				cancel()
			}
			q.waitForTSBuild(ctx, s, done, func(incoming) bool {
				t.Fatal("consumed a definition")
				return false
			})
			if len(ch) != 1 || q.remaining != 1 || q.waiting || q.pending != nil {
				t.Fatal("wait changed the inbox")
			}
		})
	}
}

func TestTSBuildWaiterCancellationJoins(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	expiry := time.NewTimer(5 * time.Second)
	defer expiry.Stop()
	started, stopped, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	workerDone := atomic.Bool{}
	got := make(chan bool, 1)
	q := interactiveReads{messages: make(chan incoming), remaining: 1}
	s := tsWaiterSession()
	v := typeView{waitForTSBuild: func(ctx context.Context, done <-chan struct{}) {
		close(started)
		q.waitForTSBuild(ctx, s, done, func(incoming) bool { return false })
		close(stopped)
	}}
	go func() {
		v.joinTSBuild(ctx, func() {
			<-ctx.Done()
			select {
			case <-release:
			case <-t.Context().Done():
			}
			workerDone.Store(true)
		})
		got <- workerDone.Load()
	}()
	select {
	case <-started:
	case <-expiry.C:
		t.Fatal("wait did not start")
	}
	cancel()
	select {
	case <-stopped:
	case <-expiry.C:
		t.Fatal("cancellation did not interrupt the wait")
	}
	select {
	case <-got:
		t.Fatal("owner returned before the worker stopped")
	default:
	}
	close(release)
	select {
	case joined := <-got:
		if !joined {
			t.Fatal("owner did not join worker")
		}
	case <-expiry.C:
		t.Fatal("owner stuck after worker stopped")
	}
}

func TestTSBuildWaiterPendingIdentity(t *testing.T) {
	for _, mode := range []string{"cancel", "replace"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			b := &tsProjectBuild{done: make(chan struct{})}
			p := &tsReferenceProject{pending: b}
			m := &manifest{tsProject: p}
			v := typeView{manifest: m, projectReader: func() tsProjectReader { return nil }}
			v.waitForTSBuild = func(_ context.Context, _ <-chan struct{}) {
				if mode == "cancel" {
					cancel()
					return
				}
				m.tsProject = nil
				close(b.done)
			}
			if v.currentTSProject(&tsInput{ctx: ctx}, nil) != nil || p.pending != b {
				t.Fatal("accepted a detached or cancelled warmup")
			}
			if mode == "cancel" && m.tsProject != p {
				t.Fatal("request cancellation discarded background work")
			}
		})
	}
}
