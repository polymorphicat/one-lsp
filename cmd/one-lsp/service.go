//go:build darwin || linux || windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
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

type endpoints struct{ workspace, snapshot, control string }

type serviceStatus struct {
	WorkspacePipe string               `json:"workspacePipe,omitempty"`
	SnapshotPipe  string               `json:"snapshotPipe,omitempty"`
	Memory        *server.MemoryReport `json:"memory,omitempty"`
	Running       bool                 `json:"running"`
	PID           int                  `json:"pid,omitempty"`
	Version       string               `json:"version,omitempty"`
	Workspaces    int32                `json:"workspaceSessions"`
	Snapshots     int32                `json:"snapshotSessions"`
}

func lockFile(path string, wait time.Duration) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		err = tryLock(f)
		if err == nil {
			return f, nil
		}
		if !lockBusy(err) || time.Now().After(deadline) {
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
	dir, err := serviceDir(home)
	if err != nil {
		return err
	}
	switch action {
	case "run":
		return serveGlobal(dir)
	case "memory", "memory-on", "memory-off":
		info, err := queryService(dir, action)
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
	stop := action == "stop" || action == "restart" || action == "upgrade"
	var request any = stop
	if action == "ensure" {
		request = "ensure"
	}
	info, err := queryService(dir, request)
	// A busy service can miss one control deadline during concurrent starts.
	// Only repeat the idempotent ensure, never an ambiguous stop or restart.
	if action == "ensure" && controlTimeout(err) {
		info, err = queryService(dir, request)
	}
	// Older services close on an unknown string. A retiring daemon may also
	// close between dial and reply. Recheck using the original boolean protocol.
	if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		info, err = queryService(dir, stop)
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
	cmd.SysProcAttr = detachedProcess()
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
			info, err = queryService(dir, false)
			if controlTimeout(err) {
				continue // The startup deadline still bounds these probes.
			}
			if err != nil {
				return err
			}
			if info.Running {
				return json.NewEncoder(os.Stdout).Encode(info)
			}
		}
	}
}

func controlTimeout(err error) bool {
	var e net.Error
	return errors.As(err, &e) && e.Timeout()
}

// No PID file or signal to an unverified PID. The old daemon acknowledges the
// request on a private control channel before it closes any client streams.
func queryService(dir string, command any) (serviceStatus, error) {
	var info serviceStatus
	conn, err := dialControl(dir)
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
	addr := newEndpoints(dir)
	workspace, err := listenPrivate(addr.workspace)
	if err != nil {
		return err
	}
	defer workspace.Close()
	snapshot, err := listenPrivate(addr.snapshot)
	if err != nil {
		return err
	}
	defer snapshot.Close()
	control, err := listenPrivate(addr.control)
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
	if err := publishEndpoints(dir, addr, clients); err != nil {
		clients.close()
		return err
	}
	// Coalesce bursts of short snapshot sessions. A quiet long-lived daemon may
	// otherwise retain pages long after the last session released its indexes.
	gc := time.AfterFunc(time.Hour, debug.FreeOSMemory)
	gc.Stop()
	defer gc.Stop()
	accept := func(listener net.Listener, options server.Options) {
		defer acceptors.Done()
		for {
			conn, err := listener.Accept()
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
		conn, err := control.Accept()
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

func runConnection(parent context.Context, conn net.Conn, opts server.Options) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer conn.Close()
	context.AfterFunc(ctx, func() { conn.Close() })
	conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	opts.WatchClient = func(pid int) {
		conn.SetReadDeadline(time.Time{})
		go watchClient(ctx, pid, cancel)
	}
	if err := server.Run(ctx, conn, conn, opts); err != nil && ctx.Err() == nil {
		log.Printf("client: %v", err)
	}
}
