//go:build unix

package control

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matthewlu070111/smart-srun/core/internal/domain"
)

// M1 -- Filling all slots and opening a 9th stalled connection must not block
// the accept loop: once a slot frees, a normal request must succeed promptly.
func TestStalledExcessConnectionDoesNotFreezeAcceptLoop(t *testing.T) {
	registry := NewRegistry()
	unblock := make(chan struct{})
	var closeOnce sync.Once
	release := func() { closeOnce.Do(func() { close(unblock) }) }
	registry.Register("version.get", func(ctx context.Context, _ json.RawMessage) (any, error) {
		select {
		case <-unblock:
			return map[string]any{"version": "2.0.0"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	client, _, _ := served(t, registry)

	// Fill all MaxConcurrentConnections slots with stalled silent connections,
	// plus a 9th connection that triggers refuse().
	stalled := make([]net.Conn, 0, MaxConcurrentConnections+1)
	defer func() {
		release()
		for _, c := range stalled {
			_ = c.Close()
		}
	}()
	for i := 0; i < MaxConcurrentConnections+1; i++ {
		c, err := net.DialTimeout("unix", client.Path, time.Second)
		if err != nil {
			t.Fatalf("dial %d: %v", i, err)
		}
		stalled = append(stalled, c)
	}
	// Give Serve a moment to dispatch the 9th connection onto the async refuse pool.
	time.Sleep(50 * time.Millisecond)

	// Free one slot from the first 8 while keeping the 9th stalled (never writing).
	_ = stalled[0].Close()
	release()

	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var err error
	for {
		_, err = client.Call(ctx, "version.get", nil)
		if err == nil || ctx.Err() != nil || !strings.Contains(err.Error(), "Busy") {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("Call after freeing one slot failed (took %s): %v", time.Since(start), err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Call stalled for %s; 9th connection blocked accept loop", elapsed)
	}
}

// H14 -- Server shutdown must return promptly even when clients hold open
// connections without sending bytes; cancelling a client context interrupts Call
// promptly with CodeCancelled.
func TestServerShutdownAndClientCancelUnblockStalledConnections(t *testing.T) {
	registry := NewRegistry()
	handlerStarted := make(chan struct{})
	handlerRelease := make(chan struct{})
	registry.Register("action.submit", func(ctx context.Context, _ json.RawMessage) (any, error) {
		close(handlerStarted)
		select {
		case <-handlerRelease:
			return map[string]any{"ok": true}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	client, stop, wait := served(t, registry)
	defer close(handlerRelease)

	// Open an idle client that never writes a byte.
	idle, err := net.DialTimeout("unix", client.Path, time.Second)
	if err != nil {
		t.Fatalf("dial idle: %v", err)
	}
	defer idle.Close()

	// Cancel a live RPC Call via its context and verify prompt CodeCancelled.
	callCtx, cancelCall := context.WithCancel(t.Context())
	callDone := make(chan error, 1)
	go func() {
		_, err := (Client{Path: client.Path, Timeout: 10 * time.Second}).Call(callCtx, "action.submit", map[string]any{})
		callDone <- err
	}()
	<-handlerStarted
	cancelStart := time.Now()
	cancelCall()
	select {
	case callErr := <-callDone:
		if code, _ := domain.CodeOf(callErr); code != domain.CodeCancelled {
			t.Errorf("code = %s, want Cancelled (err=%v)", code, callErr)
		}
		if elapsed := time.Since(cancelStart); elapsed > time.Second {
			t.Errorf("cancelled Call took %s, want immediate unblock", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled Call did not unblock")
	}

	// Shut down server while the idle connection is still open.
	stopStart := time.Now()
	stop()
	if err := wait(); err != nil {
		t.Fatalf("Serve returned error: %v", err)
	}
	if elapsed := time.Since(stopStart); elapsed > 2*time.Second {
		t.Fatalf("Serve shutdown took %s with an idle client open", elapsed)
	}
}
