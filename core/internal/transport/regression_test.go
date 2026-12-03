package transport

import (
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/matthewlu070111/smart-srun/core/internal/domain"
)

// H10 -- DNS and binding errors from Client.Do must unwrap the outer *url.Error
// so credentialed query strings never leak into returned error text.
func TestClientClassifyDoesNotLeakURLCredentialsOnDNSOrBindingError(t *testing.T) {
	binding := loopbackBinding()
	binding.DNSServers = nil // forces NewClient to hold CodeDNSFailure resolverErr
	client, err := NewClient(binding)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	const marker = "example-pass"
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		"http://portal.invalid/cgi-bin/srun_portal?username=stu&password="+marker, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	_, err = client.Do(req)
	if err == nil {
		t.Fatal("expected DNS failure")
	}
	if code, _ := domain.CodeOf(err); code != domain.CodeDNSFailure {
		t.Fatalf("code = %s, want DNSFailure", code)
	}
	if strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), "srun_portal") {
		t.Fatalf("error leaked URL/credentials: %s", err.Error())
	}
	for unwrapped := err; unwrapped != nil; unwrapped = errors.Unwrap(unwrapped) {
		if strings.Contains(unwrapped.Error(), marker) {
			t.Fatalf("wrapped cause leaked credentials: %s", unwrapped.Error())
		}
	}
}

// M17 -- TLS certificate verification failures classify as CodeTLSFailure,
// and client-level timeouts classify as CodeDeadlineExceeded.
func TestClientClassifiesTLSAndTimeoutFailures(t *testing.T) {
	t.Run("tls", func(t *testing.T) {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte("ok"))
		}))
		defer server.Close()

		var devices []string
		client := clientFor(t, &devices)
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
		_, err := client.Do(req)
		if err == nil {
			t.Fatal("self-signed TLS server was accepted")
		}
		if code, _ := domain.CodeOf(err); code != domain.CodeTLSFailure {
			t.Errorf("code = %s, want TLSFailure (err=%v)", code, err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		unblock := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-unblock:
			case <-r.Context().Done():
			}
		}))
		defer func() {
			close(unblock)
			server.Close()
		}()

		var devices []string
		client := clientFor(t, &devices)
		client.inner.Timeout = 40 * time.Millisecond
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
		_, err := client.Do(req)
		if err == nil {
			t.Fatal("timed-out request succeeded")
		}
		if code, _ := domain.CodeOf(err); code != domain.CodeDeadlineExceeded {
			t.Errorf("code = %s, want DeadlineExceeded (err=%v)", code, err)
		}
	})

	t.Run("tls record header error", func(t *testing.T) {
		if !isTLSError(tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"}) {
			t.Fatal("isTLSError returned false for tls.RecordHeaderError")
		}
	})
}

// M17 -- Pool.Retire advances p.newest so a stale generation arriving after an
// explicit Retire cannot revive an obsolete client.
func TestPoolRetirePreventsRevivingOlderGeneration(t *testing.T) {
	pool := poolFor(nil)
	if _, err := pool.Get("c1", bindingAt(2, "eth1", "192.0.2.10"), "10.0.0.1"); err != nil {
		t.Fatalf("Get gen 2: %v", err)
	}
	pool.Retire("c1", 5)
	if pool.Len() != 0 {
		t.Fatalf("pool holds %d clients after Retire(5)", pool.Len())
	}
	_, err := pool.Get("c1", bindingAt(3, "eth1", "192.0.2.10"), "10.0.0.1")
	if err == nil {
		t.Fatal("stale generation 3 was revived after Retire(5)")
	}
	if code, _ := domain.CodeOf(err); code != domain.CodeBindingChanged {
		t.Errorf("code = %s, want BindingChanged", code)
	}
	// Generation 5 itself is allowed.
	if _, err := pool.Get("c1", bindingAt(5, "eth1", "192.0.2.11"), "10.0.0.1"); err != nil {
		t.Fatalf("Get gen 5: %v", err)
	}
}

// M17 -- Per-lookup failure tracking clears on fallback success so an earlier
// failed server does not misclassify a later DNS error from a working server.
func TestResolverPerLookupFailureClearsOnSuccessfulDial(t *testing.T) {
	tracker := &lookupFailure{}
	tracker.set(domain.Errorf(domain.CodeBindingUnavailable, "bind failed"))
	if tracker.get() == nil {
		t.Fatal("expected stored failure")
	}
	tracker.set(nil)
	if tracker.get() != nil {
		t.Fatal("failure was not cleared after successful dial")
	}
	_ = netip.Addr{}
}
