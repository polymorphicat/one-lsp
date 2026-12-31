//go:build !windows

package main

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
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
