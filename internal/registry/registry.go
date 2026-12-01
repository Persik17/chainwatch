// Package registry decides which strategies can serve an address and builds
// them.
//
// This is the factory half of the design, and it lives in its own package for
// a concrete reason: it has to import every strategy implementation, and
// every strategy implementation imports the provider package. Putting the
// wiring next to the interface would make that a cycle. Keeping it here means
// the provider package never learns who implements it, and a new chain is
// added by writing one strategy and one entry in this file.
package registry

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Persik17/chainwatch/internal/addr"
	"github.com/Persik17/chainwatch/internal/httpx"
	"github.com/Persik17/chainwatch/internal/provider"
	"github.com/Persik17/chainwatch/internal/provider/blockscout"
	"github.com/Persik17/chainwatch/internal/provider/trongrid"
)

// Config is everything the factory needs to build a strategy.
type Config struct {
	// TronKey is optional and only raises TronGrid's rate limit.
	TronKey string

	// Chains restricts which EVM chains to query. Empty means Ethereum
	// only: querying six explorers by default would be six requests to
	// answer a question the user asked about one chain.
	Chains []string

	// RequestsPerSecond is the per-provider rate limit.
	RequestsPerSecond int

	// Timeout bounds one provider, retries included.
	Timeout time.Duration

	// Logger receives one line per provider call. May be nil.
	Logger provider.Logger
}

func (c Config) withDefaults() Config {
	if c.RequestsPerSecond <= 0 {
		c.RequestsPerSecond = 4
	}
	if c.Timeout <= 0 {
		c.Timeout = 20 * time.Second
	}
	if len(c.Chains) == 0 {
		c.Chains = []string{blockscout.Ethereum.Name}
	}
	return c
}

// Skip records a strategy that was not built, and why. A skip is information,
// not an error: the run continues without that chain and says so.
type Skip struct {
	Provider string
	Reason   string
}

// Set is the built strategies plus the resources behind them.
type Set struct {
	Providers []provider.Provider
	Skipped   []Skip

	closers []func()
}

// Close releases the rate limiters. Safe on a zero value.
func (s *Set) Close() {
	for _, c := range s.closers {
		c()
	}
	s.closers = nil
}

// ErrNoProviders means nothing could serve the address.
var ErrNoProviders = errors.New("registry: no provider can serve this address")

// Build returns the strategies that can serve the address.
func Build(a addr.Address, cfg Config) (*Set, error) {
	cfg = cfg.withDefaults()
	set := &Set{}

	switch a.Kind {
	case addr.KindTron:
		set.addTron(cfg)
	case addr.KindEVM:
		set.addEVM(cfg)
	default:
		return nil, fmt.Errorf("%w: %s", ErrNoProviders, a.Kind)
	}

	if len(set.Providers) == 0 {
		set.Close()
		return nil, ErrNoProviders
	}
	return set, nil
}

func (s *Set) addTron(cfg Config) {
	hc, closer := newHTTP(cfg)

	opts := []trongrid.Option{}
	if cfg.TronKey != "" {
		opts = append(opts, trongrid.WithAPIKey(cfg.TronKey))
	}

	p, err := trongrid.New(hc, opts...)
	if err != nil {
		closer()
		s.Skipped = append(s.Skipped, Skip{Provider: "trongrid", Reason: err.Error()})
		return
	}

	s.closers = append(s.closers, closer)
	s.Providers = append(s.Providers, provider.Decorate(p, cfg.Timeout, cfg.Logger))
}

func (s *Set) addEVM(cfg Config) {
	for _, name := range cfg.Chains {
		chain, ok := blockscout.ByName(name)
		if !ok {
			s.Skipped = append(s.Skipped, Skip{
				Provider: "blockscout:" + name,
				Reason:   "unknown chain, try one of: " + strings.Join(blockscout.Names(), ", "),
			})
			continue
		}

		hc, closer := newHTTP(cfg)
		p, err := blockscout.New(chain, hc)
		if err != nil {
			closer()
			s.Skipped = append(s.Skipped, Skip{Provider: "blockscout:" + chain.Name, Reason: err.Error()})
			continue
		}

		s.closers = append(s.closers, closer)
		s.Providers = append(s.Providers, provider.Decorate(p, cfg.Timeout, cfg.Logger))
	}
}

// newHTTP gives each strategy its own limiter. Sharing one across chains
// would make a busy explorer throttle a quiet one.
func newHTTP(cfg Config) (*httpx.Client, func()) {
	lim := httpx.PerSecond(cfg.RequestsPerSecond)
	hc := httpx.New(
		httpx.WithLimiter(lim),
		httpx.WithTimeout(cfg.Timeout),
		httpx.WithRetries(3),
	)
	return hc, lim.Close
}
