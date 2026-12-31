//go:build darwin || linux || windows

package main

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/polymorphicat/one-lsp/internal/server"
)

const serviceIdleTimeout = 30 * time.Second

// Admission and idle expiry share a lock across both listeners. If a connection
// wins the race it owns the service until disconnect, even before initialize.
type serviceSessions struct {
	mu     sync.Mutex
	info   serviceStatus
	idle   *time.Timer
	cancel context.CancelFunc
}

func newServiceSessions(cancel context.CancelFunc) *serviceSessions {
	s := &serviceSessions{
		info:   serviceStatus{Running: true, PID: os.Getpid(), Version: server.Version},
		cancel: cancel,
	}
	// A pre-started service may never receive its first connection.
	s.mu.Lock()
	s.armIfIdle()
	s.mu.Unlock()
	return s
}

func (s *serviceSessions) connect(snapshot bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.info.Running {
		return false
	}
	s.disarm()
	if snapshot {
		s.info.Snapshots++
	} else {
		s.info.Workspaces++
	}
	return true
}

func (s *serviceSessions) disconnect(snapshot bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if snapshot {
		s.info.Snapshots--
	} else {
		s.info.Workspaces--
	}
	s.armIfIdle()
}

func (s *serviceSessions) status(ensure bool) serviceStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ensure {
		s.armIfIdle()
	}
	return s.info
}

// Called with mu held. Stop may race an already scheduled callback, so only
// the timer for the current idle interval may initiate shutdown.
func (s *serviceSessions) armIfIdle() {
	if !s.info.Running || s.info.Workspaces != 0 || s.info.Snapshots != 0 {
		return
	}
	s.disarm()
	var timer *time.Timer
	timer = time.AfterFunc(serviceIdleTimeout, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.idle == timer {
			s.info = serviceStatus{}
			s.cancel()
		}
	})
	s.idle = timer
}

func (s *serviceSessions) disarm() {
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
}

func (s *serviceSessions) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.info.Running = false
	s.disarm()
}
