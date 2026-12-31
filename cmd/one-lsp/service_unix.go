//go:build darwin || linux

package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func serviceDir(home string) (string, error) {
	dir := filepath.Join(home, ".local", "share", "one-lsp", "run")
	if !filepath.IsAbs(dir) || len(filepath.Join(dir, "workspace.sock")) >= 104 {
		return "", fmt.Errorf("invalid or too long Unix socket directory: %s", dir)
	}
	return dir, privateDir(dir)

}

func newEndpoints(dir string) endpoints {
	return endpoints{filepath.Join(dir, "workspace.sock"), filepath.Join(dir, "snapshot.sock"), filepath.Join(dir, "control.sock")}
}
func publishEndpoints(string, endpoints, *serviceSessions) error { return nil }
func dialControl(dir string) (net.Conn, error) {
	return net.DialTimeout("unix", newEndpoints(dir).control, time.Second)
}
func detachedProcess() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }
func tryLock(f *os.File) error              { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
func lockBusy(err error) bool               { return errors.Is(err, syscall.EWOULDBLOCK) }
