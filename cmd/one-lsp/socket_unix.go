//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/polymorphicat/one-lsp/internal/server"
)

func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("expected a private socket directory owned by the current user: %s", dir)
	}
	return nil
}

func listenPrivate(path string) (*net.UnixListener, error) {
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("socket path already in use")
		}
		c, dialErr := net.DialTimeout("unix", path, 250*time.Millisecond)
		if dialErr == nil {
			c.Close()
			return nil, errors.New("socket already listening")
		}
		if !errors.Is(dialErr, syscall.ECONNREFUSED) {
			return nil, dialErr
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}

	if err := os.Chmod(path, 0600); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}

// Preserve the explicit --socket transport and its short idle timeout.
func serveSocket(path string) error {
	if !filepath.IsAbs(path) || filepath.Ext(path) != ".sock" {
		return errors.New("expected an absolute .sock path")
	}
	if err := privateDir(filepath.Dir(path)); err != nil {
		return err
	}
	// Serialize simultaneous VS Code launches and recovery after a crash.
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil
		}
		return err
	}
	listener, err := listenPrivate(path)
	if err != nil {
		return err
	}
	defer listener.Close()
	var pool server.Pool
	var mu sync.Mutex
	active := 0
	listener.SetDeadline(time.Now().Add(10 * time.Second))
	for {
		conn, err := listener.AcceptUnix()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return nil
		}
		if err != nil {
			return err
		}
		mu.Lock()
		active++
		listener.SetDeadline(time.Time{})
		mu.Unlock()
		go func() {
			runConnection(context.Background(), conn, server.Options{Pool: &pool})
			mu.Lock()
			active--
			remain := active > 0
			if !remain {
				listener.SetDeadline(time.Now().Add(2 * time.Second))
			}
			mu.Unlock()
			// An idle surviving client may not allocate enough to trigger GC.
			if remain {
				debug.FreeOSMemory()
			}
		}()
	}
}

func runConnection(parent context.Context, conn *net.UnixConn, opts server.Options) {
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
