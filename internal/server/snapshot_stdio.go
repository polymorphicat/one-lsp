package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"sync"
	"time"
)

// Keep mutations and lookups ordered on one worker. The input loop must
// still be able to receive $/cancelRequest during indexing or a long query.
type snapshotJob struct {
	req    request
	ctx    context.Context
	cancel context.CancelFunc
}
type responses struct {
	mu     sync.Mutex
	out    io.Writer
	active map[string]*snapshotJob
	err    error
}

func (r *responses) finish(j *snapshotJob, result any, failure *rpcError) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := string(j.req.ID)
	if r.active[key] != j {
		return
	}
	delete(r.active, key)
	switch j.ctx.Err() {
	case context.Canceled:
		result, failure = nil, requestCancelled()
	case context.DeadlineExceeded:
		result, failure = nil, &rpcError{-32001, "requestTimeout"}
	}
	if r.err == nil {
		r.err = reply(r.out, j.req.ID, result, failure)
	}
	j.cancel()
}
func (r *responses) register(j *snapshotJob, timeout time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	id := string(j.req.ID)
	if _, exists := r.active[id]; exists {
		return errors.New("duplicate active request id")
	}
	parent := j.ctx
	if parent == nil {
		parent = context.Background()
	}
	j.ctx, j.cancel = context.WithTimeout(parent, timeout)
	r.active[id] = j
	context.AfterFunc(j.ctx, func() { r.finish(j, nil, nil) })
	return nil
}
func (r *responses) cancel(raw json.RawMessage) {
	var p struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if j := r.active[string(p.ID)]; j != nil {
		j.cancel()
	}
}

// ServeSnapshot implements the read-only, one-root LSP transport.
// Timeouts include time spent waiting for earlier messages. A deadline or
// cancellation owns the response even if a native parser is still unwinding.
func ServeSnapshot(in io.Reader, out io.Writer, timeout time.Duration) error {
	return Run(context.Background(), in, out, Options{Snapshot: true, Timeout: timeout})
}

func serveSnapshot(ctx context.Context, messages <-chan incoming, out io.Writer, timeout time.Duration, monitor *MemoryMonitor) error {
	replies := responses{out: out, active: map[string]*snapshotJob{}}
	jobs := make(chan *snapshotJob, 64)
	var s snapshot
	s.onWork = func(p any) {
		replies.mu.Lock()
		defer replies.mu.Unlock()
		if replies.err == nil {
			replies.err = sendNotification(out, "$/progress", p)
		}
	}
	s.onProgress = func(p indexProgress) {
		replies.mu.Lock()
		defer replies.mu.Unlock()
		if replies.err == nil {
			replies.err = sendProgress(out, p)
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for j := range jobs {
			if j.ctx.Err() != nil {
				replies.finish(j, nil, nil)
				continue
			}
			busy := monitor.begin(j.req.Method)
			result, failure := s.dispatch(j.ctx, j.req)
			if busy != nil {
				busy.Add(-1)
			}
			if j.req.ID != nil {
				replies.finish(j, result, failure)
			} else if failure != nil {
				log.Printf("%s: %s", j.req.Method, failure.Message)
			}
		}
		if s.handle != nil {
			s.handle.Close()
		}
	}()
	exit := false
	err := func() error {
		for {
			var frame incoming
			select {
			case <-ctx.Done():
				return nil
			case frame = <-messages:
			}
			if frame.err == io.EOF {
				return nil
			}
			if frame.err != nil {
				return frame.err
			}
			j := &snapshotJob{ctx: ctx, req: frame.req}
			if frame.invalid {
				replies.mu.Lock()
				err := reply(out, nil, nil, &rpcError{-32700, "parse error"})
				replies.mu.Unlock()
				if err != nil {
					return err
				}
				continue
			}
			switch j.req.Method {
			case "exit":
				exit = true
				return nil
			case "$/cancelRequest":
				replies.cancel(j.req.Params)
				continue
			}
			if j.req.ID != nil {
				if err := replies.register(j, timeout); err != nil {
					return err
				}
			}
			select {
			case jobs <- j:
			case <-ctx.Done():
				if j.cancel != nil {
					j.cancel()
				}
				return nil
			}
		}
	}()
	close(jobs)
	<-done
	if err != nil {
		return err
	}
	if exit && !s.shutdown {
		return errors.New("exit before shutdown")
	}
	replies.mu.Lock()
	defer replies.mu.Unlock()
	return replies.err
}
