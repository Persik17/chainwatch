package collect

import (
	"context"
	"errors"
	"math/big"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Persik17/chainwatch/internal/core"
	"github.com/Persik17/chainwatch/internal/provider"
)

var base = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

type fake struct {
	name  string
	chain string
	out   []core.Transfer
	err   error
	delay time.Duration
	calls int32
}

func (f *fake) Name() string  { return f.name }
func (f *fake) Chain() string { return f.chain }

func (f *fake) Transfers(ctx context.Context, _ string, _ provider.Options) ([]core.Transfer, error) {
	atomic.AddInt32(&f.calls, 1)
	if f.delay > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(f.delay):
		}
	}
	return f.out, f.err
}

func mk(chain, hash string, minutesAgo int) core.Transfer {
	amt := core.NewAmount(big.NewInt(1000000), 6, "USDT")
	return core.Transfer{
		Chain:      chain,
		TxHash:     hash,
		Timestamp:  base.Add(-time.Duration(minutesAgo) * time.Minute),
		Direction:  core.DirectionOut,
		Amount:     amt,
		AmountText: amt.String(),
	}
}

func TestRunMergesAndSorts(t *testing.T) {
	t.Parallel()

	tron := &fake{name: "trongrid", chain: "TRON", out: []core.Transfer{
		mk("TRON", "t1", 10),
		mk("TRON", "t2", 50),
	}}
	eth := &fake{name: "etherscan:ethereum", chain: "ETH", out: []core.Transfer{
		mk("ETH", "e1", 30),
	}}

	got := Run(context.Background(), []provider.Provider{tron, eth}, "addr", provider.Options{})

	if len(got.Transfers) != 3 {
		t.Fatalf("got %d transfers, want 3", len(got.Transfers))
	}
	// Newest first, across chains, not grouped by provider.
	want := []string{"t1", "e1", "t2"}
	for i, w := range want {
		if got.Transfers[i].TxHash != w {
			t.Errorf("position %d = %q, want %q", i, got.Transfers[i].TxHash, w)
		}
	}
	if got.Partial() {
		t.Error("a clean run was reported as partial")
	}
}

func TestRunKeepsGoingAfterOneFailure(t *testing.T) {
	t.Parallel()

	good := &fake{name: "trongrid", chain: "TRON", out: []core.Transfer{mk("TRON", "t1", 10)}}
	bad := &fake{name: "etherscan:bsc", chain: "BSC", err: errors.New("paid tier only")}

	got := Run(context.Background(), []provider.Provider{good, bad}, "addr", provider.Options{})

	// This is the behaviour the package exists for: one explorer behind a
	// paywall must not cost the user the chain that did answer.
	if len(got.Transfers) != 1 {
		t.Fatalf("got %d transfers, want 1", len(got.Transfers))
	}
	if !got.Partial() {
		t.Error("a run with a failure was not reported as partial")
	}
	if len(got.Failures) != 1 {
		t.Fatalf("got %d failures, want 1", len(got.Failures))
	}
	if got.Failures[0].Provider != "etherscan:bsc" || got.Failures[0].Chain != "BSC" {
		t.Errorf("failure = %+v", got.Failures[0])
	}
	if got.Failures[0].Error != "paid tier only" {
		t.Errorf("failure lost the reason: %q", got.Failures[0].Error)
	}
}

func TestRunAllFailing(t *testing.T) {
	t.Parallel()

	a := &fake{name: "a", err: errors.New("down")}
	b := &fake{name: "b", err: errors.New("down")}

	got := Run(context.Background(), []provider.Provider{a, b}, "addr", provider.Options{})

	if len(got.Failures) != 2 {
		t.Errorf("got %d failures, want 2", len(got.Failures))
	}
	if got.Transfers == nil {
		t.Error("Transfers is nil; it is marshalled to JSON and ranged over")
	}
}

func TestRunFailureOrderIsStable(t *testing.T) {
	t.Parallel()

	// Goroutines finish in whatever order they like. The output must not.
	ps := []provider.Provider{
		&fake{name: "zeta", err: errors.New("x"), delay: 5 * time.Millisecond},
		&fake{name: "alpha", err: errors.New("x")},
		&fake{name: "mid", err: errors.New("x"), delay: 2 * time.Millisecond},
	}

	for i := 0; i < 10; i++ {
		got := Run(context.Background(), ps, "addr", provider.Options{})
		want := []string{"alpha", "mid", "zeta"}
		for j, w := range want {
			if got.Failures[j].Provider != w {
				t.Fatalf("run %d position %d = %q, want %q", i, j, got.Failures[j].Provider, w)
			}
		}
	}
}

func TestRunAppliesGlobalLimitAfterMerge(t *testing.T) {
	t.Parallel()

	a := &fake{name: "a", out: []core.Transfer{mk("TRON", "t1", 10), mk("TRON", "t2", 40)}}
	b := &fake{name: "b", out: []core.Transfer{mk("ETH", "e1", 20), mk("ETH", "e2", 50)}}

	// Each provider honoured limit 2 on its own page. Four rows arrived.
	// The user asked for two.
	got := Run(context.Background(), []provider.Provider{a, b}, "addr", provider.Options{Limit: 2})

	if len(got.Transfers) != 2 {
		t.Fatalf("got %d transfers, want 2", len(got.Transfers))
	}
	if got.Transfers[0].TxHash != "t1" || got.Transfers[1].TxHash != "e1" {
		t.Errorf("got %q and %q, want the two newest across chains",
			got.Transfers[0].TxHash, got.Transfers[1].TxHash)
	}
}

func TestRunIsConcurrent(t *testing.T) {
	t.Parallel()

	const delay = 80 * time.Millisecond
	ps := []provider.Provider{
		&fake{name: "a", delay: delay},
		&fake{name: "b", delay: delay},
		&fake{name: "c", delay: delay},
	}

	start := time.Now()
	Run(context.Background(), ps, "addr", provider.Options{})
	elapsed := time.Since(start)

	// Sequential would be 240ms. Allow generous slack and still catch it.
	if elapsed > 200*time.Millisecond {
		t.Errorf("three %v providers took %v; they ran one after another", delay, elapsed)
	}
}

func TestRunEmptyProviderList(t *testing.T) {
	t.Parallel()

	got := Run(context.Background(), nil, "addr", provider.Options{})
	if got.Transfers == nil || got.Failures == nil {
		t.Error("empty run returned nil slices")
	}
	if got.Partial() {
		t.Error("empty run reported as partial")
	}
}

func TestRunPropagatesCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	p := &fake{name: "slow", delay: time.Second}
	start := time.Now()
	got := Run(ctx, []provider.Provider{p}, "addr", provider.Options{})

	if time.Since(start) > 500*time.Millisecond {
		t.Error("Run waited for a provider whose context was already dead")
	}
	if len(got.Failures) != 1 {
		t.Errorf("got %d failures, want 1", len(got.Failures))
	}
}
