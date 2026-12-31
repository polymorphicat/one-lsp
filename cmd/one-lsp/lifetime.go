package main

import (
	"context"
	"os"
	"time"

	"github.com/polymorphicat/one-lsp/internal/server"
)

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
