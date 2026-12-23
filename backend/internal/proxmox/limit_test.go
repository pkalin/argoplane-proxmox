package proxmox

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// slowProxmox holds every call until free is called.
type slowProxmox struct {
	*Client
	arrived chan struct{}
	free    func()
	errs    chan error
}

func newSlowProxmox(t *testing.T) *slowProxmox {
	t.Helper()
	release := make(chan struct{})
	s := &slowProxmox{arrived: make(chan struct{}, 100), errs: make(chan error, 100), free: sync.OnceFunc(func() { close(release) })}
	s.Client = newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		s.arrived <- struct{}{}
		<-release
		w.Write([]byte(`{"data":[]}`))
	})
	t.Cleanup(s.free) // before the server closes, which waits for its handlers
	return s
}

func (s *slowProxmox) start(ctx context.Context, n int) {
	for range n {
		go func() {
			_, err := s.VMs(ctx)
			s.errs <- err
		}()
	}
}

func (s *slowProxmox) wantArrived(t *testing.T, n int) {
	t.Helper()
	for i := range n {
		select {
		case <-s.arrived:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d of %d calls reached Proxmox", i, n)
		}
	}
}

// wantWaiting checks that one more call does not get a slot.
func (s *slowProxmox) wantWaiting(t *testing.T, ctx context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := s.VMs(ctx); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "free slot") {
		t.Errorf("call beyond the limit: %v", err)
	}
	if len(s.arrived) != 0 {
		t.Error("a call beyond the limit reached Proxmox")
	}
}

func (s *slowProxmox) wantDone(t *testing.T, n int) {
	t.Helper()
	for range n {
		select {
		case err := <-s.errs:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a call did not end")
		}
	}
	if len(s.limit.all) != 0 || len(s.limit.users) != 0 {
		t.Errorf("%d shared slots and %d users left", len(s.limit.all), len(s.limit.users))
	}
}

func TestOneUserLeavesRoomForAnother(t *testing.T) {
	s := newSlowProxmox(t)
	alice, bob, carol := WithUser(t.Context(), "alice"), WithUser(t.Context(), "bob"), WithUser(t.Context(), "carol")
	s.start(alice, maxUserCalls)
	s.wantArrived(t, maxUserCalls)
	s.wantWaiting(t, alice)

	s.start(bob, maxCalls-maxUserCalls)
	s.wantArrived(t, maxCalls-maxUserCalls)
	s.wantWaiting(t, carol) // below her own limit, but all shared slots are taken

	s.free()
	s.wantDone(t, maxCalls)
}

func TestCallsWithoutUserShareOneLimit(t *testing.T) {
	s := newSlowProxmox(t)
	s.start(t.Context(), 3)
	s.start(WithUser(t.Context(), ""), maxUserCalls-3)
	s.wantArrived(t, maxUserCalls)
	s.wantWaiting(t, t.Context())
	s.free()
	s.wantDone(t, maxUserCalls)
}

func TestCancelledCallsFreeTheirSlots(t *testing.T) {
	s := newSlowProxmox(t)
	ctx, cancel := context.WithCancel(WithUser(t.Context(), "alice"))
	s.start(ctx, maxUserCalls+3)
	s.wantArrived(t, maxUserCalls)
	cancel()
	for range maxUserCalls + 3 {
		if err := <-s.errs; !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled call: %v", err)
		}
	}
	s.free()
	s.start(WithUser(t.Context(), "alice"), maxUserCalls)
	s.wantDone(t, maxUserCalls)
}
