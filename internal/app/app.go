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
	"github.com/Persik17/chainwatch/internal/sanctions"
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

	// SkipScreening turns off the OFAC check. The zero value screens,
	// because a screening tool that has to be switched on is one that is
	// usually off when it matters.
	SkipScreening bool

	// SanctionsURL overrides where the list comes from, for tests.
	SanctionsURL string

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

// Hit is one counterparty that appears on the sanctions list.
type Hit struct {
	Address   string   `json:"address"`
	Chain     string   `json:"chain"`
	Network   string   `json:"network"`
	Name      string   `json:"name"`
	Programs  []string `json:"programs"`
	EntityID  string   `json:"entity_id"`
	Transfers int      `json:"transfers"`
	Total     string   `json:"total"`
}

// Screening is the result of checking counterparties against OFAC.
//
// It reports its own state rather than just its findings. "No hits" and
// "could not load the list" look identical in a list of zero hits, and only
// one of them means anything.
type Screening struct {
	Available bool      `json:"available"`
	Source    string    `json:"source"`
	Retrieved time.Time `json:"retrieved"`
	Stale     bool      `json:"stale"`
	Entries   int       `json:"entries"`
	Checked   int       `json:"checked"`
	Error     string    `json:"error,omitempty"`

	// Subject is the watched address itself, when it is designated. Found
	// by looking at a listed wallet and noticing the report said "no
	// matches": counterparties were screened and the subject was not, which
	// is the one finding nobody would want left out.
	Subject []Hit `json:"subject"`

	Hits []Hit `json:"hits"`
}

// Response is the answer, in the shape both front ends render.
type Response struct {
	Report    metrics.Report    `json:"report"`
	Transfers []core.Transfer   `json:"transfers"`
	Failures  []collect.Failure `json:"failures"`
	Skipped   []Skip            `json:"skipped"`
	Screening Screening         `json:"screening"`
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

	out.Screening = screen(ctx, parsed.Value, res.Transfers, req)
	return out, nil
}

// screen checks every counterparty against the OFAC list.
//
// A failure here never fails the run. Screening is an addition to the report,
// and losing it should cost the reader the sanctions section, not the
// transfers they asked for. What it must not do is fail quietly: the section
// says whether the check ran, against how many entries, and how old they are.
func screen(ctx context.Context, subject string, transfers []core.Transfer, req Request) Screening {
	out := Screening{Hits: []Hit{}, Subject: []Hit{}}
	if req.SkipScreening {
		return out
	}

	opts := []sanctions.Option{}
	if req.SanctionsURL != "" {
		opts = append(opts, sanctions.WithURL(req.SanctionsURL))
	}

	list, err := sanctions.NewLoader(opts...).Load(ctx)
	if err != nil {
		out.Error = err.Error()
		return out
	}

	out.Available = true
	out.Source = list.Source
	out.Retrieved = list.Retrieved
	out.Stale = list.Stale
	out.Entries = list.Len()

	// The subject first. A designated wallet is the headline, and it is not
	// its own counterparty, so screening the transfers alone would miss it.
	for _, e := range list.Lookup(subject) {
		out.Subject = append(out.Subject, Hit{
			Address:   subject,
			Network:   e.Network,
			Name:      e.Name,
			Programs:  e.Programs,
			EntityID:  e.EntityID,
			Transfers: len(transfers),
		})
	}
	out.Checked++

	// Aggregated per address so a counterparty seen in twenty transfers is
	// one finding with a total, not twenty findings.
	type agg struct {
		hit   Hit
		total core.Amount
	}
	order := []string{}
	byAddr := map[string]*agg{}

	for _, t := range transfers {
		k := sanctions.Key(t.Counterparty)
		if a, seen := byAddr[k]; seen {
			if a != nil {
				a.hit.Transfers++
				a.total = a.total.Add(t.Amount)
			}
			continue
		}

		entries := list.Lookup(t.Counterparty)
		out.Checked++
		if len(entries) == 0 {
			byAddr[k] = nil // remembered so it is not looked up again
			continue
		}

		e := entries[0]
		byAddr[k] = &agg{
			hit: Hit{
				Address:   t.Counterparty,
				Chain:     t.Chain,
				Network:   e.Network,
				Name:      e.Name,
				Programs:  e.Programs,
				EntityID:  e.EntityID,
				Transfers: 1,
			},
			total: t.Amount,
		}
		order = append(order, k)
	}

	for _, k := range order {
		a := byAddr[k]
		a.hit.Total = a.total.Format()
		out.Hits = append(out.Hits, a.hit)
	}
	return out
}
