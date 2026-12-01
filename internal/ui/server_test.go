package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func do(t *testing.T, s *Server, method, target string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(method, target, nil)
	req.Host = "127.0.0.1:8099"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestServesTheEmbeddedPage(t *testing.T) {
	t.Parallel()

	rec := do(t, NewServer("test", ""), http.MethodGet, "/")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	// The interface is compiled in, so there is nothing to install next to
	// the binary and nothing to lose when it is copied somewhere else.
	for _, want := range []string{"<title>chainwatch</title>", "app.css", "app.js"} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}

func TestServesTheEmbeddedAssets(t *testing.T) {
	t.Parallel()

	s := NewServer("test", "")

	for _, path := range []string{"/app.css", "/app.js"} {
		rec := do(t, s, http.MethodGet, path)
		if rec.Code != http.StatusOK {
			t.Errorf("%s status = %d, want 200", path, rec.Code)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("%s is empty", path)
		}
	}
}

func TestMeta(t *testing.T) {
	t.Parallel()

	rec := do(t, NewServer("1.2.3", ""), http.MethodGet, "/api/meta")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var got struct {
		Version string   `json:"version"`
		Chains  []string `json:"chains"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Version != "1.2.3" {
		t.Errorf("version = %q", got.Version)
	}
	if len(got.Chains) == 0 {
		t.Error("no chains offered; the chain field would have no suggestions")
	}
}

func TestPingUpdatesTheHeartbeat(t *testing.T) {
	t.Parallel()

	s := NewServer("test", "")
	s.lastPing.Store(time.Now().Add(-time.Hour).UnixMilli())

	if s.Idle() < time.Minute {
		t.Fatal("test setup failed to age the heartbeat")
	}

	rec := do(t, s, http.MethodPost, "/api/ping")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if s.Idle() > time.Second {
		t.Errorf("Idle() = %v after a ping, want about zero", s.Idle())
	}
}

func TestPingRejectsGet(t *testing.T) {
	t.Parallel()

	// A heartbeat that a prefetch or a crawler could trigger would keep the
	// process alive after the window was gone.
	rec := do(t, NewServer("test", ""), http.MethodGet, "/api/ping")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}

func TestReportRejectsBadAddress(t *testing.T) {
	t.Parallel()

	rec := do(t, NewServer("test", ""), http.MethodGet, "/api/report?address=nope")

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}

	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// The page renders this string directly, so it has to be a sentence a
	// person can act on rather than a status code.
	if !strings.Contains(got["error"], "unrecognized address") {
		t.Errorf("error = %q", got["error"])
	}
}

func TestReportRejectsUnknownChain(t *testing.T) {
	t.Parallel()

	rec := do(t, NewServer("test", ""), http.MethodGet,
		"/api/report?address=0xdac17f958d2ee523a2206206994597c13d831ec7&chains=solana")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func TestRejectsForeignHost(t *testing.T) {
	t.Parallel()

	// The listener is bound to loopback, so nothing off the machine can
	// connect. This covers the other case: a page on the internet pointing
	// a hostname at 127.0.0.1 and having the browser ask on its behalf.
	req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
	req.Host = "evil.example.com"
	rec := httptest.NewRecorder()

	NewServer("test", "").Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
}

func TestAcceptsLoopbackNames(t *testing.T) {
	t.Parallel()

	s := NewServer("test", "")

	for _, host := range []string{"127.0.0.1:9000", "localhost:9000", "LOCALHOST", "[::1]:9000"} {
		req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("host %q got %d, want 200", host, rec.Code)
		}
	}
}

func TestSplitList(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want int
	}{
		{"", 0},
		{"   ", 0},
		{"ethereum", 1},
		{"ethereum,optimism", 2},
		{" ethereum , optimism ", 2},
		{"ethereum,,optimism", 2},
		{",", 0},
	}

	for _, tc := range tests {
		if got := splitList(tc.in); len(got) != tc.want {
			t.Errorf("splitList(%q) = %v, want %d items", tc.in, got, tc.want)
		}
	}
}

func TestAtoiOr(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want int
	}{
		{"", 0},
		{"7", 7},
		{" 7 ", 7},
		{"0", 0},
		{"-3", 0},  // a negative limit is a typo, not a request
		{"abc", 0}, // and so is a word
	}

	for _, tc := range tests {
		if got := atoiOr(tc.in, 0); got != tc.want {
			t.Errorf("atoiOr(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestReportRejectsUnknownDirection(t *testing.T) {
	t.Parallel()

	rec := do(t, NewServer("test", ""), http.MethodGet,
		"/api/report?address=TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t&direction=sideways")

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}

	var got map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	// The message names the valid options: the select cannot produce a bad
	// value, but a hand-edited URL can.
	if !strings.Contains(got["error"], "out, in or all") {
		t.Errorf("error = %q", got["error"])
	}
}
