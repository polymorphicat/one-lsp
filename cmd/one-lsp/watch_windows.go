package main

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// Hold a process handle, so PID reuse cannot keep a disconnected session alive.
func watchClient(ctx context.Context, pid int, cancel context.CancelFunc) {
	if pid <= 0 || pid == os.Getpid() {
		return
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			cancel()
		}
		return
	}
	defer windows.CloseHandle(h)
	for ctx.Err() == nil {
		result, err := windows.WaitForSingleObject(h, uint32(time.Second/time.Millisecond))
		if err != nil {
			return
		}
		if result == windows.WAIT_OBJECT_0 {
			cancel()
			return
		}
	}
}
