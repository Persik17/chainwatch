// Package app is the use case, with no opinion about how it is driven.
//
// Both front ends call Run: the terminal command and the desktop window. That
// is the point of having it. A feature added here appears in both without
// either knowing about the other, and neither can drift into having its own
// slightly different idea of what a report is.
package app

import (
	"context"
	"fmt"
	"time"

	"github.com/Persik17/chainwatch/internal/addr"
	"github.com/Persik17/chainwatch/internal/collect"
	"github.com/Persik17/chainwatch/internal/core"
	"github.com/Persik17/chainwatch/internal/metrics"
	"github.com/Persik17/chainwatch/internal/provider"
	"github.com/Persik17/chainwatch/internal/registry"
	"github.com/Persik17/chainwatch/internal/tokens"
)

// Defaults applied to a zero field in Request.
const (
	DefaultLimit   = 100
	DefaultTimeout = 20 * time.Second
	DefaultRPS     = 4
)

// Request is one question about one address.
type Request struct {
	Address string

	// Flow is "out" (the default), "in" or "all".
	Flow    string
	Chains  []string
	Tokens  []string
	Days    int
	Limit   int
	TopN    int
	Timeout time.Duration
	RPS     int

	// TronKey is optional and only raises the TronGrid rate limit.
	TronKey string

	// Logger receives one line per provider call. May be nil.
	Logger provider.Logger
}

func (r Request) withDefaults() Request {
	if r.Limit <= 0 {
		r.Limit = DefaultLimit
	}
	if r.TopN <= 0 {
		r.TopN = metrics.DefaultTopN
	}
	if r.Timeout <= 0 {
		r.Timeout = DefaultTimeout
	}
	if r.RPS <= 0 {
		r.RPS = DefaultRPS
	}
	return r
}

// Skip is a source that was never attempted, and why.
type Skip struct {
	Provider string `json:"provider"`
	Reason   string `json:"reason"`
}

// Response is the answer, in the shape both front ends render.
type Response struct {
	Report    metrics.Report    `json:"report"`
	Transfers []core.Transfer   `json:"transfers"`
	Failures  []collect.Failure `json:"failures"`
	Skipped   []Skip            `json:"skipped"`
}

// Partial reports whether some sources are missing from the answer.
func (r Response) Partial() bool { return len(r.Failures) > 0 }

// Run validates the address, queries every source that can serve it, and
// computes the report.
//
// The clock is read once, here, and passed down. Metrics never calls
// time.Now itself, which is what keeps it a pure function and testable.
func Run(ctx context.Context, req Request) (Response, error) {
	req = req.withDefaults()

	flow, ok := provider.ParseFlow(req.Flow)
	if !ok {
		return Response{}, fmt.Errorf("unknown direction %q: use out, in or all", req.Flow)
	}

	parsed, err := addr.Parse(req.Address)
	if err != nil {
		return Response{}, err
	}

	set, err := registry.Build(parsed, registry.Config{
		TronKey:           req.TronKey,
		Chains:            req.Chains,
		RequestsPerSecond: req.RPS,
		Timeout:           req.Timeout,
		Logger:            req.Logger,
	})
	if err != nil {
		return Response{}, fmt.Errorf("%s: %w", parsed.Kind, err)
	}
	defer set.Close()

	contracts, symbols := tokens.Resolve(req.Tokens)
	opt := provider.Options{
		Flow:      flow,
		Limit:     req.Limit,
		Contracts: contracts,
		Symbols:   symbols,
	}
	if req.Days > 0 {
		opt.Since = time.Now().UTC().AddDate(0, 0, -req.Days)
	}

	res := collect.Run(ctx, set.Providers, parsed.Value, opt)
	now := time.Now().UTC()

	out := Response{
		Report:    metrics.Compute(parsed.Value, res.Transfers, now, metrics.Options{TopN: req.TopN, Flow: flow.Label()}),
		Transfers: res.Transfers,
		Failures:  res.Failures,
		Skipped:   make([]Skip, 0, len(set.Skipped)),
	}
	for _, s := range set.Skipped {
		out.Skipped = append(out.Skipped, Skip{Provider: s.Provider, Reason: s.Reason})
	}
	return out, nil
}
