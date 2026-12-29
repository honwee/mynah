package signaling

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"mynah/internal/session"
)

// An unknown session reaches the normal JSON error path (HTTP 200) without
// needing a live worker. The guard must reject excess requests before that.
func checkVisitorRequest(t *testing.T, h http.Handler, method, path, addr string, want int) {
	t.Helper()
	const origin = "https://bi.example.com"
	req := httptest.NewRequest(method, path, strings.NewReader(`{"sessionid":"missing"}`))
	req.RemoteAddr = addr
	req.Header.Set("Origin", origin)
	if method == http.MethodOptions {
		req.Header.Set("Access-Control-Request-Method", "POST")
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != want {
		t.Fatalf("%s %s from %s = %d, want %d (body: %s)", method, path, addr, rr.Code, want, rr.Body)
	}
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != origin {
		t.Fatalf("%s %s allow-origin = %q, want %q", method, path, got, origin)
	}
}

func TestIsSpeakingRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(session.NewManager(nil, nil, nil), "", nil)
		s.SetRateLimit(1)
		h := s.Handler()
		const addr = "192.0.2.1:1234"

		// Preflight must leave the entire polling burst available.
		checkVisitorRequest(t, h, "OPTIONS", "/is_speaking", addr, http.StatusNoContent)
		for range 300 {
			checkVisitorRequest(t, h, "POST", "/is_speaking", addr, http.StatusOK)
		}
		checkVisitorRequest(t, h, "POST", "/is_speaking", "192.0.2.1:5678", http.StatusTooManyRequests)
		checkVisitorRequest(t, h, "OPTIONS", "/is_speaking", addr, http.StatusNoContent)
		checkVisitorRequest(t, h, "POST", "/is_speaking", "192.0.2.2:1234", http.StatusOK)

		// Polling cannot spend the one token reserved for visitor controls.
		checkVisitorRequest(t, h, "POST", "/human", addr, http.StatusOK)
		checkVisitorRequest(t, h, "POST", "/human", addr, http.StatusTooManyRequests)

		time.Sleep(200 * time.Millisecond)
		checkVisitorRequest(t, h, "POST", "/is_speaking", addr, http.StatusOK)
		checkVisitorRequest(t, h, "POST", "/is_speaking", addr, http.StatusTooManyRequests)
	})
}

func TestIsSpeakingRateLimitDisabled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(session.NewManager(nil, nil, nil), "", nil)
		s.SetRateLimit(1)
		s.SetRateLimit(0)
		h := s.Handler()
		const addr = "192.0.2.1:1234"
		for range 301 {
			checkVisitorRequest(t, h, "POST", "/is_speaking", addr, http.StatusOK)
		}
		for range 2 {
			checkVisitorRequest(t, h, "POST", "/human", addr, http.StatusOK)
		}
	})
}
