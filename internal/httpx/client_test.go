package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type payload struct {
	OK   bool   `json:"ok"`
	Name string `json:"name"`
}

func testClient(opts ...Option) *Client {
	base := []Option{WithBackoff(time.Millisecond), WithTimeout(2 * time.Second)}
	return New(append(base, opts...)...)
}

func TestGetJSONDecodes(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("Accept = %q", got)
		}
		if r.Header.Get("User-Agent") == "" {
			t.Error("User-Agent was not set")
		}
		if got := r.Header.Get("X-Key"); got != "secret" {
			t.Errorf("X-Key = %q, want \"secret\"", got)
		}
		_, _ = w.Write([]byte(`{"ok":true,"name":"usdt"}`))
	}))
	defer srv.Close()

	var out payload
	err := testClient().GetJSON(context.Background(), srv.URL, map[string]string{"X-Key": "secret"}, &out)
	if err != nil {
		t.Fatalf("GetJSON returned error: %v", err)
	}
	if !out.OK || out.Name != "usdt" {
		t.Errorf("decoded %+v, want {true usdt}", out)
	}
}

func TestGetJSONRetriesServerErrors(t *testing.T) {
	t.Parallel()

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if atomic.AddInt32(&calls, 1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	var out payload
	if err := testClient().GetJSON(context.Background(), srv.URL, nil, &out); err != nil {
		t.Fatalf("GetJSON returned error: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Errorf("server was called %d times, want 3", got)
	}
	if !out.OK {
		t.Error("payload was not decoded after the retries")
	}
}

func TestGetJSONDoesNotRetryClientErrors(t *testing.T) {
	t.Parallel()

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"bad api key"}`))
	}))
	defer srv.Close()

	var out payload
	err := testClient().GetJSON(context.Background(), srv.URL, nil, &out)
	if err == nil {
		t.Fatal("GetJSON accepted a 403")
	}
	if !errors.Is(err, ErrStatus) {
		t.Errorf("error = %v, want ErrStatus", err)
	}

	var se *StatusError
	if !errors.As(err, &se) || se.Code != http.StatusForbidden {
		t.Errorf("error did not carry the status code: %v", err)
	}
	// A wrong key is not a transient failure. Retrying it would spend the
	// rate limit three times to learn the same thing.
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("server was called %d times, want 1", got)
	}
}

func TestGetJSONRetriesRateLimit(t *testing.T) {
	t.Parallel()

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	var out payload
	if err := testClient().GetJSON(context.Background(), srv.URL, nil, &out); err != nil {
		t.Fatalf("GetJSON returned error: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Errorf("server was called %d times, want 2", got)
	}
}

func TestGetJSONGivesUpAndWrapsLastError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	var out payload
	err := testClient(WithRetries(2)).GetJSON(context.Background(), srv.URL, nil, &out)
	if err == nil {
		t.Fatal("GetJSON eventually succeeded against a server that never does")
	}
	if !strings.Contains(err.Error(), "3 attempts") {
		t.Errorf("error does not report the attempt count: %v", err)
	}
	if !errors.Is(err, ErrStatus) {
		t.Errorf("wrapped error lost its type: %v", err)
	}
}

func TestGetJSONStopsOnCancelledContext(t *testing.T) {
	t.Parallel()

	released := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-released
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	defer close(released)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	var out payload
	err := testClient().GetJSON(ctx, srv.URL, nil, &out)

	if err == nil {
		t.Fatal("GetJSON ignored the deadline")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("GetJSON took %v to notice a 50ms deadline", elapsed)
	}
}

func TestGetJSONRejectsInvalidJSON(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html>maintenance</html>`))
	}))
	defer srv.Close()

	var out payload
	// An explorer answering 200 with an HTML error page is a real failure
	// mode and must not look like an empty result.
	if err := testClient(WithRetries(0)).GetJSON(context.Background(), srv.URL, nil, &out); err == nil {
		t.Fatal("GetJSON accepted an HTML body as JSON")
	}
}

func TestRetryAfter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want time.Duration
	}{
		{"5", 5 * time.Second},
		{"1", time.Second},
		{"0", 0},
		{"-3", 0},
		{"99999", 0},
		{"soon", 0},
		{"", 0},
	}

	for _, tc := range tests {
		if got := retryAfter(tc.in); got != tc.want {
			t.Errorf("retryAfter(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
