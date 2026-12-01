// Package ui serves the desktop window: a small HTTP server bound to
// loopback, an interface compiled into the binary, and nothing else.
//
// This is a window rendered by a browser engine rather than by native
// widgets. The honest reason is the toolchain: Fyne and Wails both need cgo
// and a C compiler on Windows, and requiring one to build a tool that reads
// public JSON is a poor trade. What this gives up is a native look. What it
// keeps is a single static binary with no dependencies, no build step for
// the front end, and the same code path as the terminal command.
package ui

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Persik17/chainwatch/internal/app"
	"github.com/Persik17/chainwatch/internal/provider/blockscout"
)

//go:embed static
var assets embed.FS

// Server answers the window.
type Server struct {
	version string
	tronKey string
	mux     *http.ServeMux

	// lastPing is the heartbeat the page sends. A window that was closed
	// stops pinging, which is how the process learns to exit.
	lastPing atomic.Int64
}

// NewServer builds the server and its routes.
func NewServer(version, tronKey string) *Server {
	s := &Server{version: version, tronKey: tronKey, mux: http.NewServeMux()}
	s.lastPing.Store(time.Now().UnixMilli())

	static, err := fs.Sub(assets, "static")
	if err != nil {
		panic("ui: embedded assets missing: " + err.Error())
	}

	s.mux.Handle("/", http.FileServer(http.FS(static)))
	s.mux.HandleFunc("/api/meta", s.handleMeta)
	s.mux.HandleFunc("/api/report", s.handleReport)
	s.mux.HandleFunc("/api/ping", s.handlePing)

	return s
}

// Handler returns the routes behind a guard.
func (s *Server) Handler() http.Handler { return loopbackOnly(s.mux) }

// Idle reports how long since the window last said it was there.
func (s *Server) Idle() time.Duration {
	last := time.UnixMilli(s.lastPing.Load())
	return time.Since(last)
}

// loopbackOnly rejects anything that did not arrive addressed to this
// machine.
//
// The listener is already bound to 127.0.0.1, so nothing off the machine can
// connect. This covers the other case: a page on the internet resolving a
// hostname to 127.0.0.1 and having the browser talk to this server with the
// user's own credentials. Checking the Host header costs nothing and closes
// it.
func loopbackOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		switch strings.ToLower(host) {
		case "localhost", "127.0.0.1", "[::1]", "::1":
			next.ServeHTTP(w, r)
		default:
			http.Error(w, "forbidden", http.StatusForbidden)
		}
	})
}

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.lastPing.Store(time.Now().UnixMilli())
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMeta(w http.ResponseWriter, _ *http.Request) {
	chains := make([]string, 0, len(blockscout.Known()))
	for _, c := range blockscout.Known() {
		chains = append(chains, c.Name)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version": s.version,
		"chains":  chains,
	})
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	req := app.Request{
		Address:       q.Get("address"),
		Flow:          q.Get("direction"),
		Chains:        splitList(q.Get("chains")),
		Tokens:        splitList(q.Get("token")),
		Days:          atoiOr(q.Get("days"), 0),
		SkipScreening: q.Get("screen") == "0",
		Limit:         atoiOr(q.Get("limit"), 0),
		TronKey:       s.tronKey,
	}

	// A browser tab that was closed mid-request should not leave providers
	// talking to explorers, so the request context is the one that is used.
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	res, err := app.Run(ctx, req)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, res)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func atoiOr(s string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return fallback
	}
	return n
}
