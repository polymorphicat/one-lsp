package server

import (
	"context"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
)

// Definition bursts use the ordinary bounded checker while one larger
// immutable snapshot is parsed. A build outlives the triggering request,
// never the session's project reservation. It cannot read files, client
// buffers, or a request cache after launch.
type tsProjectBuild struct {
	done    chan struct{}
	stop    context.CancelFunc
	program *tsbridge.ReferenceProject // read only after done
}

func startTSBuild(config string, files *tsbridge.FileSet, texts map[string]string) *tsProjectBuild {
	ctx, stop := context.WithTimeout(context.Background(), tsProjectIdle)
	b := &tsProjectBuild{stop: stop, done: make(chan struct{})}
	go func() {
		defer close(b.done)
		defer stop()
		b.program = tsbridge.NewReferenceProject(ctx, config, files, texts)
	}()
	return b
}

func (p *tsReferenceProject) building() bool {
	if p == nil || p.pending == nil {
		return false
	}
	select {
	case <-p.pending.done:
		return false
	default:
		return true
	}
}

func (p *tsReferenceProject) matchesBuffer(name, text string) bool {
	if p.pending == nil {
		return p.program.Matches(name, text)
	}
	for i := range p.inputs {
		if p.inputs[i].name == name {
			return p.inputs[i].text == text
		}
	}
	return false
}

// joinTSBuild keeps this request's unpublished program and process slot
// private until all compiler work stops, even if the request is cancelled
// or the session loop hits a barrier before the worker finishes.
func (v *typeView) joinTSBuild(ctx context.Context, build func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		build()
	}()
	defer func() { <-done }()
	if v.waitForTSBuild != nil {
		v.waitForTSBuild(ctx, done)
	} else if v.betweenBatches != nil {
		v.betweenBatches()
	}
}
