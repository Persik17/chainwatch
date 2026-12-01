// Package metrics turns a list of transfers into the handful of numbers
// worth looking at.
//
// Compute is a pure function of its inputs, including the clock, which is
// passed in rather than read. That is what makes every number here testable
// without a network, a database or a sleep.
//
// One rule shapes the whole design: amounts of different tokens are never
// added together. A total that mixes USDT and DAI is not a number, it is a
// category error that happens to compile. Everything value-based is therefore
// computed per token, and the counterparty breakdown is reported for the
// dominant token with the token named, so the reader always knows what the
// shares are shares of.
package metrics

import (
	"sort"
	"strings"
	"time"

	"github.com/Persik17/chainwatch/internal/core"
)

// Defaults used when Options leaves a field at zero.
const (
	DefaultTopN        = 5
	DefaultBurstWindow = time.Hour
)

// Options tunes the report.
type Options struct {
	// Flow labels the report: the same numbers describe money leaving or
	// money arriving, and a reader must not have to guess which.
	Flow string

	// TopN is how many counterparties to list.
	TopN int

	// BurstWindow is the sliding window used to find the busiest stretch.
	BurstWindow time.Duration
}

func (o Options) withDefaults() Options {
	if o.TopN <= 0 {
		o.TopN = DefaultTopN
	}
	if o.BurstWindow <= 0 {
		o.BurstWindow = DefaultBurstWindow
	}
	if o.Flow == "" {
		o.Flow = "outgoing"
	}
	return o
}

// Window describes when the activity happened.
type Window struct {
	First      time.Time     `json:"first"`
	Last       time.Time     `json:"last"`
	Span       time.Duration `json:"span"`
	LongestGap time.Duration `json:"longest_gap"`
	GapStarted time.Time     `json:"gap_started"`
}

// TokenStat aggregates one token. Every amount here is in that token.
type TokenStat struct {
	Token   core.Token `json:"token"`
	Chain   string     `json:"chain"`
	Count   int        `json:"count"`
	Total   string     `json:"total"`
	Largest string     `json:"largest"`
	Median  string     `json:"median"`

	total core.Amount
}

// Counterparty is one destination address, aggregated within one token.
type Counterparty struct {
	Address  string    `json:"address"`
	Chain    string    `json:"chain"`
	Count    int       `json:"count"`
	Total    string    `json:"total"`
	SharePct float64   `json:"share_pct"`
	LastSeen time.Time `json:"last_seen"`
}

// Burst is the busiest stretch found.
type Burst struct {
	Window    time.Duration `json:"window"`
	Count     int           `json:"count"`
	StartedAt time.Time     `json:"started_at"`
}

// Report is everything the renderer prints.
type Report struct {
	Address     string    `json:"address"`
	Flow        string    `json:"flow"`
	GeneratedAt time.Time `json:"generated_at"`
	Transfers   int       `json:"transfers"`

	Window Window      `json:"window"`
	Tokens []TokenStat `json:"tokens"`

	// DominantToken is the token with the most transfers, and the one the
	// counterparty section is about.
	DominantToken core.Token `json:"dominant_token"`

	TopCounterparties    []Counterparty `json:"top_counterparties"`
	UniqueCounterparties int            `json:"unique_counterparties"`

	// Top1SharePct and Top5SharePct measure concentration within the
	// dominant token. A wallet paying one destination looks very different
	// from one paying forty, and that difference is usually the story.
	Top1SharePct float64 `json:"top1_share_pct"`
	Top5SharePct float64 `json:"top5_share_pct"`

	// RoundAmounts counts transfers that are a whole number of tokens.
	// Organic payments carry fractions; manual ones tend not to.
	RoundAmounts   int     `json:"round_amounts"`
	RoundAmountPct float64 `json:"round_amount_pct"`

	Burst Burst `json:"burst"`
}

// Compute builds the report. The input is not modified.
func Compute(address string, in []core.Transfer, now time.Time, opt Options) Report {
	opt = opt.withDefaults()

	rep := Report{
		Address:           address,
		Flow:              opt.Flow,
		GeneratedAt:       now,
		Transfers:         len(in),
		Burst:             Burst{Window: opt.BurstWindow},
		Tokens:            []TokenStat{},
		TopCounterparties: []Counterparty{},
	}
	if len(in) == 0 {
		return rep
	}

	ts := make([]core.Transfer, len(in))
	copy(ts, in)
	sort.SliceStable(ts, func(i, j int) bool { return ts[i].Timestamp.Before(ts[j].Timestamp) })

	rep.Window = computeWindow(ts)
	rep.Burst = computeBurst(ts, opt.BurstWindow)
	rep.Tokens, rep.DominantToken = computeTokens(ts)
	rep.RoundAmounts, rep.RoundAmountPct = computeRound(ts)
	rep.UniqueCounterparties = countUnique(ts)

	dominant := filterToken(ts, rep.DominantToken)
	rep.TopCounterparties, rep.Top1SharePct, rep.Top5SharePct = computeCounterparties(dominant, opt.TopN)

	return rep
}

// computeWindow needs ts sorted ascending.
func computeWindow(ts []core.Transfer) Window {
	w := Window{First: ts[0].Timestamp, Last: ts[len(ts)-1].Timestamp}
	w.Span = w.Last.Sub(w.First)

	for i := 1; i < len(ts); i++ {
		if gap := ts[i].Timestamp.Sub(ts[i-1].Timestamp); gap > w.LongestGap {
			w.LongestGap = gap
			w.GapStarted = ts[i-1].Timestamp
		}
	}
	return w
}

// computeBurst slides a window over the sorted timestamps with two indices,
// so it stays linear rather than comparing every pair.
func computeBurst(ts []core.Transfer, window time.Duration) Burst {
	best := Burst{Window: window, Count: 1, StartedAt: ts[0].Timestamp}

	left := 0
	for right := range ts {
		for ts[right].Timestamp.Sub(ts[left].Timestamp) > window {
			left++
		}
		if n := right - left + 1; n > best.Count {
			best.Count = n
			best.StartedAt = ts[left].Timestamp
		}
	}
	return best
}

func computeTokens(ts []core.Transfer) ([]TokenStat, core.Token) {
	type bucket struct {
		token   core.Token
		chain   string
		amounts []core.Amount
		total   core.Amount
		largest core.Amount
	}

	order := []string{}
	buckets := map[string]*bucket{}

	for _, t := range ts {
		k := t.Chain + "/" + t.Token.Key()
		b, ok := buckets[k]
		if !ok {
			b = &bucket{token: t.Token, chain: t.Chain, total: t.Amount.Zero(), largest: t.Amount.Zero()}
			buckets[k] = b
			order = append(order, k)
		}
		b.amounts = append(b.amounts, t.Amount)
		b.total = b.total.Add(t.Amount)
		if t.Amount.Cmp(b.largest) > 0 {
			b.largest = t.Amount
		}
	}

	out := make([]TokenStat, 0, len(order))
	for _, k := range order {
		b := buckets[k]
		out = append(out, TokenStat{
			Token:   b.token,
			Chain:   b.chain,
			Count:   len(b.amounts),
			Total:   b.total.String(),
			Largest: b.largest.String(),
			Median:  median(b.amounts).String(),
			total:   b.total,
		})
	}

	// Most transfers wins; ties break on the token key so two runs over the
	// same data always name the same dominant token.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Token.Key() < out[j].Token.Key()
	})

	return out, out[0].Token
}

// median takes the lower middle for an even count: it is an observed value
// rather than an average of two, which keeps it an amount of real money.
func median(in []core.Amount) core.Amount {
	sorted := make([]core.Amount, len(in))
	copy(sorted, in)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Cmp(sorted[j]) < 0 })
	return sorted[(len(sorted)-1)/2]
}

func computeRound(ts []core.Transfer) (int, float64) {
	n := 0
	for _, t := range ts {
		if t.Amount.IsRound(0) {
			n++
		}
	}
	return n, float64(n) / float64(len(ts)) * 100
}

func countUnique(ts []core.Transfer) int {
	seen := map[string]struct{}{}
	for _, t := range ts {
		seen[t.Chain+"/"+strings.ToLower(t.Counterparty)] = struct{}{}
	}
	return len(seen)
}

func filterToken(ts []core.Transfer, token core.Token) []core.Transfer {
	out := make([]core.Transfer, 0, len(ts))
	for _, t := range ts {
		if t.Token.Key() == token.Key() {
			out = append(out, t)
		}
	}
	return out
}

func computeCounterparties(ts []core.Transfer, topN int) ([]Counterparty, float64, float64) {
	if len(ts) == 0 {
		return []Counterparty{}, 0, 0
	}

	type agg struct {
		addr     string
		chain    string
		count    int
		total    core.Amount
		lastSeen time.Time
	}

	order := []string{}
	byAddr := map[string]*agg{}
	grand := ts[0].Amount.Zero()

	for _, t := range ts {
		k := strings.ToLower(t.Counterparty)
		a, ok := byAddr[k]
		if !ok {
			a = &agg{addr: t.Counterparty, chain: t.Chain, total: t.Amount.Zero()}
			byAddr[k] = a
			order = append(order, k)
		}
		a.count++
		a.total = a.total.Add(t.Amount)
		if t.Timestamp.After(a.lastSeen) {
			a.lastSeen = t.Timestamp
		}
		grand = grand.Add(t.Amount)
	}

	all := make([]Counterparty, 0, len(order))
	for _, k := range order {
		a := byAddr[k]
		all = append(all, Counterparty{
			Address:  a.addr,
			Chain:    a.chain,
			Count:    a.count,
			Total:    a.total.String(),
			SharePct: a.total.Share(grand),
			LastSeen: a.lastSeen,
		})
	}

	sort.SliceStable(all, func(i, j int) bool {
		if all[i].SharePct != all[j].SharePct {
			return all[i].SharePct > all[j].SharePct
		}
		return all[i].Address < all[j].Address
	})

	var top1, top5 float64
	for i, c := range all {
		if i == 0 {
			top1 = c.SharePct
		}
		if i < 5 {
			top5 += c.SharePct
		}
	}

	if len(all) > topN {
		all = all[:topN]
	}
	return all, top1, top5
}
