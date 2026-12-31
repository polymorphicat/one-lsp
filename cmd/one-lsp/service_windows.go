package main

import (
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func serviceDir(_ string) (string, error) {
	local, err := os.UserCacheDir() // %LOCALAPPDATA%
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(local) {
		return "", errors.New("expected absolute LOCALAPPDATA")
	}
	dir := filepath.Join(local, "one-lsp", "run")
	return dir, os.MkdirAll(dir, 0700)
}

func tryLock(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}

func lockBusy(err error) bool { return errors.Is(err, windows.ERROR_LOCK_VIOLATION) }

func detachedProcess() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
}

// A fresh name on every start prevents a different account from reserving
// predictable pipe names. Only publish them once all three listeners exist.
func newEndpoints(_ string) endpoints {
	prefix := `\\.\pipe\one-lsp-` + rand.Text()
	return endpoints{prefix + "-workspace", prefix + "-snapshot", prefix + "-control"}
}

func listenPrivate(path string) (net.Listener, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	// go-winio also rejects remote pipe clients.
	listener, err := winio.ListenPipe(path, &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;" + user.User.Sid.String() + ")",
		InputBufferSize:    64 * 1024, OutputBufferSize: 64 * 1024,
	})
	if err != nil {
		return nil, err
	}
	// Before the first Accept, winio holds a disconnected reservation.
	// Windows returns PIPE_BUSY here. Wine can expose that reservation as
	// connectable, swallowing the first real client. Drain it before advertising.
	if name, err := windows.UTF16PtrFromString(path); err == nil {
		h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.SECURITY_SQOS_PRESENT|windows.SECURITY_ANONYMOUS, 0)
		if err == nil {
			windows.CloseHandle(h)
		}
	}
	return listener, nil
}

func publishEndpoints(dir string, addr endpoints, clients *serviceSessions) error {
	clients.mu.Lock()
	clients.info.WorkspacePipe = addr.workspace
	clients.info.SnapshotPipe = addr.snapshot
	clients.mu.Unlock()
	lock, err := discoveryLock(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	tmp := filepath.Join(dir, "control.tmp")
	if err := os.WriteFile(tmp, []byte(addr.control), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "control.pipe"))
}

var localControl = regexp.MustCompile(`^\\\\\.\\pipe\\one-lsp-[A-Z2-7]{26}-control$`)

// Windows can deny a rename while the old destination is open. Serialize
// just the metadata I/O, including memory probes outside command.lock.
// Never hold this lock while dialing or waiting for a service response.
func discoveryLock(dir string) (*os.File, error) {
	return lockFile(filepath.Join(dir, "discovery.lock"), time.Second)
}

func readDiscovery(dir string) ([]byte, error) {
	lock, err := discoveryLock(dir)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	return os.ReadFile(filepath.Join(dir, "control.pipe"))
}

func dialControl(dir string) (net.Conn, error) {
	path, err := readDiscovery(dir)
	if err != nil {
		return nil, err
	}
	if !localControl.Match(path) {
		return nil, errors.New("invalid One LSP control pipe")
	}
	timeout := time.Second
	return winio.DialPipe(string(path), &timeout)
}

func serveSocket(string) error {
	return errors.New("--socket requires Unix; use service ensure and workspacePipe on Windows")
}
