// Package httpx is the one place that talks to the network. Retries, rate
// limiting and timeouts live here so that a provider implementation stays a
// description of one explorer's API and nothing else.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strconv"
	"time"
)

// Errors this package reports. Callers match on these rather than on strings.
var (
	ErrLimiterClosed = errors.New("httpx: limiter closed")
	ErrStatus        = errors.New("httpx: unexpected status")
	ErrBodyTooLarge  = errors.New("httpx: response body too large")
)

// StatusError carries the status code so callers can tell a rate limit from a
// bad request without parsing text.
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%v: %d: %s", ErrStatus, e.Code, e.Body)
}

func (e *StatusError) Is(target error) bool { return target == ErrStatus }

// maxBody caps what a single response may be. An explorer that starts
// streaming gigabytes should fail loudly rather than fill memory quietly.
const maxBody = 16 << 20

// Client is an HTTP client that retries the failures worth retrying.
//
// Built with functional options: the zero-argument New gives a client that is
// already safe to use, and every knob is opt-in. That keeps call sites honest,
// since a reader sees only the settings that were deliberately changed.
type Client struct {
	http      *http.Client
	limiter   *Limiter
	retries   int
	backoff   time.Duration
	userAgent string
	rand      *rand.Rand
}

// Option configures a Client.
type Option func(*Client)

// WithTimeout bounds a single request, retries excluded.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) { c.http.Timeout = d }
}

// WithLimiter attaches a token bucket. The client does not own it and will
// not close it: a caller may share one limiter across several clients that
// hit the same host.
func WithLimiter(l *Limiter) Option {
	return func(c *Client) { c.limiter = l }
}

// WithRetries sets how many times a retryable failure is tried again.
func WithRetries(n int) Option {
	return func(c *Client) {
		if n >= 0 {
			c.retries = n
		}
	}
}

// WithBackoff sets the first backoff step; each retry doubles it.
func WithBackoff(d time.Duration) Option {
	return func(c *Client) { c.backoff = d }
}

// WithUserAgent sets the User-Agent header.
func WithUserAgent(ua string) Option {
	return func(c *Client) { c.userAgent = ua }
}

// WithHTTPClient swaps the underlying client, which is how tests point the
// whole stack at an httptest server.
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) { c.http = h }
}

// New builds a client with sane defaults and applies the options in order.
func New(opts ...Option) *Client {
	c := &Client{
		http:      &http.Client{Timeout: 15 * time.Second},
		retries:   3,
		backoff:   250 * time.Millisecond,
		userAgent: "chainwatch/1.0 (+https://github.com/Persik17/chainwatch)",
		//nolint:gosec // jitter does not need a cryptographic source
		rand: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// GetJSON performs a GET and decodes the body into out.
//
// Retries cover exactly the failures that a second attempt can fix: 429, 5xx,
// and transport errors. A 4xx other than 429 is the caller's mistake and is
// returned immediately, because retrying a bad API key just burns the rate
// limit three times instead of once.
func (c *Client) GetJSON(ctx context.Context, url string, headers map[string]string, out any) error {
	var lastErr error

	for attempt := 0; attempt <= c.retries; attempt++ {
		if attempt > 0 {
			if err := c.sleep(ctx, c.delayFor(attempt, lastErr)); err != nil {
				return err
			}
		}

		if c.limiter != nil {
			if err := c.limiter.Wait(ctx); err != nil {
				return err
			}
		}

		err := c.once(ctx, url, headers, out)
		if err == nil {
			return nil
		}
		lastErr = err

		if !retryable(err) || ctx.Err() != nil {
			return err
		}
	}

	return fmt.Errorf("after %d attempts: %w", c.retries+1, lastErr)
}

func (c *Client) once(ctx context.Context, url string, headers map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("do request: %w", err)
	}
	defer func() {
		// Drain before closing so the connection returns to the pool.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return &StatusError{Code: resp.StatusCode, Body: string(snippet)}
	}

	body := io.LimitReader(resp.Body, maxBody+1)
	data, err := io.ReadAll(body)
	if err != nil {
		return fmt.Errorf("read body: %w", err)
	}
	if len(data) > maxBody {
		return ErrBodyTooLarge
	}

	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode json: %w", err)
	}
	return nil
}

// delayFor grows the wait exponentially and adds jitter, so that several
// providers that started together do not retry in lockstep. A Retry-After
// header, when the server sent one, wins over the computed value.
func (c *Client) delayFor(attempt int, lastErr error) time.Duration {
	var se *StatusError
	if errors.As(lastErr, &se) && se.Code == http.StatusTooManyRequests {
		if d := retryAfter(se.Body); d > 0 {
			return d
		}
	}

	d := c.backoff << (attempt - 1)
	jitter := time.Duration(c.rand.Int63n(int64(d/2) + 1))
	return d + jitter
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// retryAfter reads a plain seconds value. The HTTP-date form is allowed by
// the spec but no explorer in this tool uses it, so it is deliberately not
// handled rather than handled badly.
func retryAfter(v string) time.Duration {
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 || n > 120 {
		return 0
	}
	return time.Duration(n) * time.Second
}

// retryable reports whether trying the same request again could help.
func retryable(err error) bool {
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code == http.StatusTooManyRequests || se.Code >= 500
	}
	// Transport errors: connection reset, DNS hiccup, timeout mid-flight.
	return !errors.Is(err, context.Canceled) &&
		!errors.Is(err, context.DeadlineExceeded) &&
		!errors.Is(err, ErrBodyTooLarge)
}
