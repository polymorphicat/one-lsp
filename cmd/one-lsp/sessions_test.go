//go:build darwin || linux || windows

package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestServiceIdleAfterLastClient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s := newServiceSessions(cancel)
		defer s.close()

		check := func(workspaces, snapshots int32) {
			t.Helper()
			synctest.Wait()
			info := s.status(false)
			if ctx.Err() != nil || !info.Running || info.Workspaces != workspaces || info.Snapshots != snapshots {
				t.Fatalf("expected %d workspaces and %d snapshots, got %+v, %v", workspaces, snapshots, info, ctx.Err())
			}
		}
		s.connect(false)
		s.connect(true)
		s.connect(false)
		check(2, 1)
		s.disconnect(false)
		s.disconnect(false)
		time.Sleep(2 * serviceIdleTimeout)
		check(0, 1) // A quiet snapshot keeps the daemon alive without the editor.
		s.disconnect(true)

		time.Sleep(serviceIdleTimeout - time.Second)
		check(0, 0)
		s.connect(false)
		time.Sleep(2 * serviceIdleTimeout)
		check(1, 0)
		s.disconnect(false)

		time.Sleep(serviceIdleTimeout - time.Second)
		check(0, 0)
		time.Sleep(time.Second)
		synctest.Wait()
		if ctx.Err() == nil || s.status(false).Running || s.connect(true) {
			t.Fatal("expired daemon must stop and reject new sessions")
		}
	})
}

func TestServiceEnsureRenewsStartupGraceButStatusDoesNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s := newServiceSessions(cancel)
		defer s.close()
		time.Sleep(serviceIdleTimeout - time.Second)
		s.status(true) // A new launcher needs time to connect.
		for range 2 {
			time.Sleep(serviceIdleTimeout/2 - time.Second)
			if !s.status(false).Running {
				t.Fatal("ensure did not extend the idle deadline")
			}
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if ctx.Err() == nil {
			t.Fatal("polling status kept an unused service alive")
		}
	})
}

func TestServiceIdleConnectionRace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for i := range 100 {
			ctx, cancel := context.WithCancel(t.Context())
			s := newServiceSessions(cancel)
			// Race each endpoint against expiry. An accepted socket must
			// never be cancelled by a timer from a previous idle interval.
			open := make(chan bool, 1)
			time.AfterFunc(serviceIdleTimeout, func() { open <- s.connect(i%2 == 0) })
			time.Sleep(serviceIdleTimeout)
			synctest.Wait()
			if admitted := <-open; admitted != (ctx.Err() == nil) {
				t.Fatalf("admitted=%t, service error=%v", admitted, ctx.Err())
			}
			s.close()
			cancel()
		}
	})
}
