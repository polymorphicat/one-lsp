package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
)

func TestWindowsDiscoveryAndLocks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "one.lock")
	f, err := lockFile(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if other, err := lockFile(path, 0); err == nil || !lockBusy(err) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("expected exclusive lock, got %v", err)
	}
	f.Close()
	again, err := lockFile(path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	again.Close()

	a, b := newEndpoints(dir), newEndpoints(dir)
	if a == b || !localControl.MatchString(a.control) || localControl.MatchString(a.workspace) || localControl.MatchString(a.snapshot) {
		t.Fatal("invalid endpoints")
	}
	if err := os.WriteFile(filepath.Join(dir, "control.pipe"), []byte(`\\other\pipe\remote`), 0600); err != nil {
		t.Fatal(err)
	}
	if c, err := dialControl(dir); err == nil || errors.Is(err, os.ErrNotExist) {
		if c != nil {
			c.Close()
		}
		t.Fatal("expected invalid endpoint rejection")
	}
}

func TestWindowsPipeFirstConnection(t *testing.T) {
	addr := newEndpoints("").workspace
	listener, err := listenPrivate(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	result := make(chan error, 1)
	go func() {
		c, err := listener.Accept()
		if err == nil {
			defer c.Close()
			_, err = c.Write([]byte("ok"))
		}
		result <- err
	}()
	timeout := 2 * time.Second
	c, err := winio.DialPipe(addr, &timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(timeout))
	var data [2]byte
	if _, err := io.ReadFull(c, data[:]); err != nil || string(data[:]) != "ok" {
		t.Fatalf("first connection: %q, %v", data, err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestWindowsPublishWhileLauncherReads(t *testing.T) {
	dir := t.TempDir()
	var sessions serviceSessions
	first, second := newEndpoints(dir), newEndpoints(dir)
	if err := publishEndpoints(dir, first, &sessions); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		for range 50 {
			data, err := readDiscovery(dir)
			if err != nil {
				done <- err
				return
			}
			if string(data) != first.control && string(data) != second.control {
				done <- errors.New("reader saw partial discovery data")
				return
			}
		}
		done <- nil
	}()
	<-started
	for range 30 {
		if err := publishEndpoints(dir, second, &sessions); err != nil {
			t.Fatalf("launcher blocked restart: %v", err)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	data, err := readDiscovery(dir)
	if err != nil || string(data) != second.control {
		t.Fatalf("new reader: %q, %v", data, err)
	}
}
