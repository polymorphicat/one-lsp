//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/polymorphicat/one-lsp/internal/server"
)

type serviceStatus struct {
	Memory     *server.MemoryReport `json:"memory,omitempty"`
	Running    bool                 `json:"running"`
	PID        int                  `json:"pid,omitempty"`
	Version    string               `json:"version,omitempty"`
	Workspaces int32                `json:"workspaceSessions"`
	Snapshots  int32                `json:"snapshotSessions"`
}

func lockFile(path string, wait time.Duration) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(deadline) {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// Commands are serialized even across upgrades. The child has a separate
// lifetime lock, so a crashed launcher cannot leave two active listeners.
func service(action string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".local", "share", "one-lsp", "run")
	if !filepath.IsAbs(dir) || len(filepath.Join(dir, "workspace.sock")) >= 104 {
		return fmt.Errorf("invalid or too long Unix socket directory: %s", dir)
	}
	if err = privateDir(dir); err != nil {
		return err
	}
	switch action {
	case "run":
		return serveGlobal(dir)
	case "memory", "memory-on", "memory-off":
		info, err := queryService(filepath.Join(dir, "control.sock"), action)
		if errors.Is(err, io.EOF) || (err == nil && info.Running && info.Memory == nil) {
			return errors.New("memory reporting unavailable, check the running One LSP version")
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(info)
	case "ensure", "status", "stop", "restart", "upgrade":
	default:
		return errors.New("usage: one-lsp service ensure|status|restart|stop|memory [on|off]")
	}
	lock, err := lockFile(filepath.Join(dir, "command.lock"), 10*time.Second)
	if err != nil {
		return err
	}
	defer lock.Close()
	control := filepath.Join(dir, "control.sock")
	stop := action == "stop" || action == "restart" || action == "upgrade"
	var request any = stop
	if action == "ensure" {
		request = "ensure"
	}
	info, err := queryService(control, request)
	// Older services close on an unknown string. A retiring daemon may also
	// close between dial and reply. Recheck using the original boolean protocol.
	if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		info, err = queryService(control, stop)
	}
	if err != nil {
		return err
	}
	// Upgrading an unused installation needn't start a background process.
	if action == "status" || (action == "upgrade" && !info.Running) || (action == "ensure" && info.Running) {
		return json.NewEncoder(os.Stdout).Encode(info)
	}
	// Wait for pending requests and SQLite handles to close before rebinding.
	old, err := lockFile(filepath.Join(dir, "service.lock"), 4*time.Second)
	if err != nil {
		return err
	}
	old.Close()
	if action == "stop" {
		return json.NewEncoder(os.Stdout).Encode(serviceStatus{})
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "service", "run")
	cmd.Dir = home
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case <-deadline:
			return errors.New("timed out starting One LSP")
		case err := <-exited:
			return fmt.Errorf("One LSP exited during startup (%v), check %s", err, dir)
		case <-time.After(20 * time.Millisecond):
			info, err = queryService(control, false)
			if err != nil {
				return err
			}
			if info.Running {
				return json.NewEncoder(os.Stdout).Encode(info)
			}
		}
	}
}

// No PID file or signal to an unverified PID. The old daemon acknowledges the
// request on a private control channel before it closes any client streams.
func queryService(path string, command any) (serviceStatus, error) {
	var info serviceStatus
	conn, err := net.DialTimeout("unix", path, time.Second)
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist) {
		return info, nil
	}
	if err != nil {
		return info, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	if err = json.NewEncoder(conn).Encode(command); err != nil {
		return info, err
	}
	err = json.NewDecoder(conn).Decode(&info)
	return info, err
}

// Boolean requests retain the original status/stop protocol, including for
// older launchers. Only the user's private control socket can toggle sampling.
func controlRequest(conn net.Conn, clients *serviceSessions, monitor *server.MemoryMonitor) bool {
	var command any
	if json.NewDecoder(io.LimitReader(conn, 128)).Decode(&command) != nil {
		return false
	}
	info := clients.status(command == "ensure")
	var report server.MemoryReport
	switch command {
	case true, false, "ensure":
		json.NewEncoder(conn).Encode(info)
		return command == true
	case "memory":
		report = monitor.Read()
	case "memory-on":
		report = monitor.Start()
	case "memory-off":
		report = monitor.Stop()
	default:
		return false
	}
	info.Memory = &report
	json.NewEncoder(conn).Encode(info)
	return false
}

func serveGlobal(dir string) error {
	lifetime, err := lockFile(filepath.Join(dir, "service.lock"), 0)
	if err != nil {
		return err
	}
	defer lifetime.Close()
	// The endpoint, never initialize options, selects the trust boundary.
	workspace, err := listenPrivate(filepath.Join(dir, "workspace.sock"))
	if err != nil {
		return err
	}
	defer workspace.Close()
	snapshot, err := listenPrivate(filepath.Join(dir, "snapshot.sock"))
	if err != nil {
		return err
	}
	defer snapshot.Close()
	control, err := listenPrivate(filepath.Join(dir, "control.sock"))
	if err != nil {
		return err
	}
	defer control.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var pool server.Pool
	monitor := &server.MemoryMonitor{Pool: &pool}
	defer monitor.Stop()
	var sessions, acceptors sync.WaitGroup
	clients := newServiceSessions(cancel)
	// Coalesce bursts of short snapshot sessions. A quiet long-lived daemon may
	// otherwise retain pages long after the last session released its indexes.
	gc := time.AfterFunc(time.Hour, debug.FreeOSMemory)
	gc.Stop()
	defer gc.Stop()
	accept := func(listener *net.UnixListener, options server.Options) {
		defer acceptors.Done()
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				cancel()
				return
			}
			if !clients.connect(options.Snapshot) {
				conn.Close()
				return
			}
			sessions.Add(1)
			go func() {
				defer sessions.Done()
				runConnection(ctx, conn, options)
				clients.disconnect(options.Snapshot)
				gc.Reset(time.Second)
			}()
		}
	}
	acceptors.Add(2)
	go accept(workspace, server.Options{Pool: &pool, Monitor: monitor})
	go accept(snapshot, server.Options{Snapshot: true, Timeout: 30 * time.Second, Monitor: monitor})
	context.AfterFunc(ctx, func() { control.Close() })
	for {
		conn, err := control.AcceptUnix()
		if err != nil {
			break
		}
		conn.SetDeadline(time.Now().Add(time.Second))
		stop := controlRequest(conn, clients, monitor)
		conn.Close()
		if stop {
			break
		}
	}
	clients.close()
	cancel()
	workspace.Close()
	snapshot.Close()
	acceptors.Wait()
	done := make(chan struct{})
	go func() { sessions.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	return nil
}
