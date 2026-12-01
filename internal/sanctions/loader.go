package sanctions

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// DefaultURL is the OFAC SDN list, published without credentials.
const DefaultURL = "https://www.treasury.gov/ofac/downloads/sdn.csv"

// DefaultTTL is how long a cached copy is considered current. The list
// changes on the order of days, so re-downloading six megabytes on every run
// buys nothing.
const DefaultTTL = 24 * time.Hour

// maxDownload caps the download. The file is about six megabytes; a hundred
// is an outage, not a list.
const maxDownload = 100 << 20

// Loader fetches the list and keeps a copy on disk.
type Loader struct {
	url      string
	cacheDir string
	ttl      time.Duration
	client   *http.Client
}

// Option configures a Loader.
type Option func(*Loader)

// WithURL overrides the source, which is how the tests point it at a local
// server.
func WithURL(u string) Option { return func(l *Loader) { l.url = u } }

// WithCacheDir overrides where the copy is kept.
func WithCacheDir(d string) Option { return func(l *Loader) { l.cacheDir = d } }

// WithTTL overrides how long a cached copy stays current.
func WithTTL(d time.Duration) Option { return func(l *Loader) { l.ttl = d } }

// WithHTTPClient overrides the client.
func WithHTTPClient(c *http.Client) Option { return func(l *Loader) { l.client = c } }

// NewLoader builds a loader. The cache goes in the user cache directory
// unless told otherwise.
func NewLoader(opts ...Option) *Loader {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}

	l := &Loader{
		url:      DefaultURL,
		cacheDir: filepath.Join(dir, "chainwatch"),
		ttl:      DefaultTTL,
		client:   &http.Client{Timeout: 90 * time.Second},
	}
	for _, o := range opts {
		o(l)
	}
	return l
}

func (l *Loader) cachePath() string { return filepath.Join(l.cacheDir, "ofac-sdn.csv") }

// Load returns the list, preferring a current cache and falling back to a
// stale one.
//
// The order matters. A fresh cache is used without touching the network. An
// expired cache still causes a download attempt, and if that fails the old
// copy is used with Stale set, because screening against a list from last
// week beats not screening at all, as long as the report says which it was.
// Only when there is no copy at all does this fail.
func (l *Loader) Load(ctx context.Context) (*List, error) {
	if data, modTime, err := l.readCache(); err == nil {
		if time.Since(modTime) < l.ttl {
			return Parse(bytes.NewReader(data), l.url+" (cached)", modTime)
		}

		list, err := l.download(ctx)
		if err == nil {
			return list, nil
		}

		stale, perr := Parse(bytes.NewReader(data), l.url+" (cached, stale)", modTime)
		if perr != nil {
			// Both wrapped: a caller may want to match ErrNoData, and a reader
			// wants to see why the download failed.
			return nil, fmt.Errorf("%w: download failed (%w) and cache is unreadable", ErrNoData, err)
		}
		stale.Stale = true
		return stale, nil
	}

	return l.download(ctx)
}

func (l *Loader) download(ctx context.Context) (*List, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.url, nil)
	if err != nil {
		return nil, fmt.Errorf("sanctions: build request: %w", err)
	}
	req.Header.Set("User-Agent", "chainwatch (+https://github.com/Persik17/chainwatch)")

	resp, err := l.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sanctions: download: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDownload))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sanctions: download: unexpected status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload))
	if err != nil {
		return nil, fmt.Errorf("sanctions: read body: %w", err)
	}

	now := time.Now()
	list, err := Parse(bytes.NewReader(data), l.url, now)
	if err != nil {
		return nil, err
	}

	// Written only after it parsed: caching a file that cannot be read back
	// would poison every later run until the TTL expired.
	l.writeCache(data)
	return list, nil
}

func (l *Loader) readCache() ([]byte, time.Time, error) {
	p := l.cachePath()

	st, err := os.Stat(p)
	if err != nil {
		return nil, time.Time{}, err
	}
	data, err := os.ReadFile(p) //nolint:gosec // path is built by this package
	if err != nil {
		return nil, time.Time{}, err
	}
	return data, st.ModTime(), nil
}

// writeCache is best effort: a read-only cache directory should slow the next
// run down, not break this one.
func (l *Loader) writeCache(data []byte) {
	if err := os.MkdirAll(l.cacheDir, 0o755); err != nil {
		return
	}

	tmp := l.cachePath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil { //nolint:gosec // public list, not a secret
		return
	}
	// Rename rather than write in place, so a run interrupted mid-write
	// never leaves a truncated list behind.
	if err := os.Rename(tmp, l.cachePath()); err != nil {
		_ = os.Remove(tmp)
	}
}
