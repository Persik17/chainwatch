// Package collect runs every strategy at once and merges what comes back.
//
// The design decision worth naming is partial failure. One explorer being
// down, rate limited or newly behind a paywall must not cost the user the
// data the other explorers returned. So a failing provider contributes an
// entry to Failures, the run continues, and the report says plainly which
// chains are missing from it. The alternative, failing the whole command on
// the first error, produces a tool that stops working on exactly the days
// you need it.
package collect

import (
	"context"
	"sort"
	"sync"

	"github.com/Persik17/chainwatch/internal/core"
	"github.com/Persik17/chainwatch/internal/provider"
)

// Failure records one strategy that did not answer.
type Failure struct {
	Provider string `json:"provider"`
	Chain    string `json:"chain"`
	Error    string `json:"error"`
}

// Result is the merged outcome of a run.
type Result struct {
	Transfers []core.Transfer `json:"transfers"`
	Failures  []Failure       `json:"failures"`
}

// Partial reports whether some chains are missing from the result.
func (r Result) Partial() bool { return len(r.Failures) > 0 }

// Run queries every provider concurrently and merges the transfers.
//
// Each provider writes into its own slot rather than into a shared slice, so
// there is no lock on the hot path and the merge order does not depend on
// which goroutine finished first. Determinism comes from sorting at the end,
// not from hoping the scheduler is consistent.
func Run(ctx context.Context, ps []provider.Provider, address string, opt provider.Options) Result {
	res := Result{Transfers: []core.Transfer{}, Failures: []Failure{}}
	if len(ps) == 0 {
		return res
	}

	type slot struct {
		transfers []core.Transfer
		failure   *Failure
	}
	slots := make([]slot, len(ps))

	var wg sync.WaitGroup
	for i, p := range ps {
		wg.Add(1)
		go func(i int, p provider.Provider) {
			defer wg.Done()

			ts, err := p.Transfers(ctx, address, opt)
			if err != nil {
				slots[i].failure = &Failure{
					Provider: p.Name(),
					Chain:    p.Chain(),
					Error:    err.Error(),
				}
				return
			}
			slots[i].transfers = ts
		}(i, p)
	}
	wg.Wait()

	for _, s := range slots {
		if s.failure != nil {
			res.Failures = append(res.Failures, *s.failure)
			continue
		}
		res.Transfers = append(res.Transfers, s.transfers...)
	}

	core.SortByTimeDesc(res.Transfers)
	sort.SliceStable(res.Failures, func(i, j int) bool {
		return res.Failures[i].Provider < res.Failures[j].Provider
	})

	// A global limit has to be applied after the merge: each provider
	// honoured it on its own page, and twenty from three chains is sixty.
	if opt.Limit > 0 && len(res.Transfers) > opt.Limit {
		res.Transfers = res.Transfers[:opt.Limit]
	}

	return res
}
