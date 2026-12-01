package provider

import (
	"context"
	"time"

	"github.com/Persik17/chainwatch/internal/core"
)

// This file is the decorator half of the design. Each wrapper adds one
// behaviour and knows nothing about which strategy it wraps, so a new
// explorer gets timeouts, uniform filtering and logging for free the moment
// it satisfies the interface. The alternative, a base struct every strategy
// embeds, would put the same code in the inheritance path of things that do
// not need it.

// Logger is the small slice of a logger this package needs. Narrow on
// purpose: *log.Logger satisfies it, and so does a test spy.
type Logger interface {
	Printf(format string, v ...any)
}

// WithTimeout gives a strategy its own deadline.
//
// Worth having because the collector waits for every provider: without a
// per-strategy bound, one explorer having a bad afternoon decides how long
// the whole command takes.
func WithTimeout(p Provider, d time.Duration) Provider {
	if d <= 0 {
		return p
	}
	return &timeoutProvider{Provider: p, timeout: d}
}

type timeoutProvider struct {
	Provider
	timeout time.Duration
}

func (t *timeoutProvider) Transfers(ctx context.Context, address string, opt Options) ([]core.Transfer, error) {
	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	return t.Provider.Transfers(ctx, address, opt)
}

// WithClientSideFilter makes every strategy honour the full Options set.
//
// This is the wrapper that earns the pattern. TronGrid filters outgoing
// transfers and a time range server side, through only_from and
// min_timestamp. The Etherscan family does neither: tokentx returns both
// directions, takes at most one contract address, and bounds a range by block
// number rather than by time. Without this wrapper the same flags would mean
// different things depending on which chain the address happened to be on,
// which is the kind of inconsistency nobody notices until the numbers
// disagree.
func WithClientSideFilter(p Provider) Provider {
	return &filterProvider{Provider: p}
}

type filterProvider struct {
	Provider
}

func (f *filterProvider) Transfers(ctx context.Context, address string, opt Options) ([]core.Transfer, error) {
	ts, err := f.Provider.Transfers(ctx, address, opt)
	if err != nil {
		return nil, err
	}
	return Filter(ts, opt), nil
}

// WithLogging reports timing and outcome for one strategy.
func WithLogging(p Provider, log Logger) Provider {
	if log == nil {
		return p
	}
	return &loggingProvider{Provider: p, log: log}
}

type loggingProvider struct {
	Provider
	log Logger
}

func (l *loggingProvider) Transfers(ctx context.Context, address string, opt Options) ([]core.Transfer, error) {
	start := time.Now()
	ts, err := l.Provider.Transfers(ctx, address, opt)
	elapsed := time.Since(start).Round(time.Millisecond)

	if err != nil {
		l.log.Printf("%s: failed after %s: %v", l.Provider.Name(), elapsed, err)
		return nil, err
	}
	l.log.Printf("%s: %d transfers in %s", l.Provider.Name(), len(ts), elapsed)
	return ts, nil
}

// Decorate applies the standard stack in the order that makes sense:
// filtering sits closest to the strategy so the log line reports the count a
// caller will actually see, and the timeout wraps everything so it covers the
// whole call rather than part of it.
func Decorate(p Provider, timeout time.Duration, log Logger) Provider {
	p = WithClientSideFilter(p)
	p = WithLogging(p, log)
	p = WithTimeout(p, timeout)
	return p
}
