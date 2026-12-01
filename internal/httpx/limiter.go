package httpx

import (
	"context"
	"sync"
	"time"
)

// Limiter is a token bucket. Public explorers hand out a few requests per
// second and answer the rest with 429, so every provider owns one of these
// and nothing reaches the network without passing through it first.
//
// Written by hand rather than pulled from x/time/rate: it is twenty lines,
// it keeps the module dependency free, and the behaviour under cancellation
// is something worth being explicit about.
type Limiter struct {
	tokens chan struct{}

	stopOnce sync.Once
	stop     chan struct{}
}

// NewLimiter allows burst requests immediately and then refills one token
// every interval. A non-positive burst is treated as one.
func NewLimiter(burst int, interval time.Duration) *Limiter {
	if burst < 1 {
		burst = 1
	}

	l := &Limiter{
		tokens: make(chan struct{}, burst),
		stop:   make(chan struct{}),
	}
	for i := 0; i < burst; i++ {
		l.tokens <- struct{}{}
	}

	if interval > 0 {
		go l.refill(interval)
	}
	return l
}

// PerSecond is the common case: n requests per second, bursting up to n.
func PerSecond(n int) *Limiter {
	if n < 1 {
		n = 1
	}
	return NewLimiter(n, time.Second/time.Duration(n))
}

func (l *Limiter) refill(interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()

	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
			// Non-blocking: a full bucket simply drops the token.
			select {
			case l.tokens <- struct{}{}:
			default:
			}
		}
	}
}

// Wait blocks until a token is free, the context is done, or the limiter is
// closed. It returns the context error on cancellation so callers can treat a
// timeout here exactly like a timeout anywhere else.
func (l *Limiter) Wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	select {
	case <-l.tokens:
		return nil
	case <-l.stop:
		return ErrLimiterClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops the refill goroutine. Safe to call more than once, which
// matters because providers are closed by whoever built them and the registry
// does not track whether a limiter is shared.
func (l *Limiter) Close() {
	l.stopOnce.Do(func() { close(l.stop) })
}
