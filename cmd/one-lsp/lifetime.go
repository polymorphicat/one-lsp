package main

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"

	"github.com/polymorphicat/one-lsp/internal/server"
)

// Some launchers keep a copy of the stdio pipes after the editor dies. Monitor
// the process named by LSP, not an arbitrary shell or the snapshot's root.
func watchClient(ctx context.Context, pid int, cancel context.CancelFunc) {
	if pid <= 0 || pid == os.Getpid() {
		return
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	defer process.Release()
	parent := pid == os.Getppid()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		err := process.Signal(syscall.Signal(0))
		// EPERM and unsupported probes are not proof of death.
		if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) || (parent && pid != os.Getppid()) {
			cancel()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func runStdio(snapshot bool, timeout time.Duration) error {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- server.Run(ctx, os.Stdin, os.Stdout, server.Options{
			Snapshot: snapshot, Timeout: timeout,
			WatchClient: func(pid int) { go watchClient(ctx, pid, stop) },
		})
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		// Give SQLite and pending downloads a chance to close. If a parser
		// or a blocked stdout cannot return, don't leave an orphan process.
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		return nil
	}
}
