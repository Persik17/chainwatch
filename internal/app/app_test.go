package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Persik17/chainwatch/internal/addr"
	"github.com/Persik17/chainwatch/internal/metrics"
	"github.com/Persik17/chainwatch/internal/registry"
)

func TestRunRejectsBadAddress(t *testing.T) {
	t.Parallel()

	// Validation happens before anything reaches the network, so a typo
	// costs nothing and both front ends get the same message.
	_, err := Run(context.Background(), Request{Address: "not-an-address"})
	if !errors.Is(err, addr.ErrUnknown) {
		t.Errorf("error = %v, want ErrUnknown", err)
	}
}

func TestRunRejectsTronChecksum(t *testing.T) {
	t.Parallel()

	_, err := Run(context.Background(), Request{Address: "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6u"})
	if !errors.Is(err, addr.ErrChecksum) {
		t.Errorf("error = %v, want ErrChecksum", err)
	}
}

func TestRunReportsUnknownChain(t *testing.T) {
	t.Parallel()

	_, err := Run(context.Background(), Request{
		Address: "0xdac17f958d2ee523a2206206994597c13d831ec7",
		Chains:  []string{"solana"},
	})
	if !errors.Is(err, registry.ErrNoProviders) {
		t.Fatalf("error = %v, want ErrNoProviders", err)
	}
	// The address family belongs in the message: "no provider" alone does
	// not tell the reader whether they mistyped the chain or the address.
	if !strings.Contains(err.Error(), string(addr.KindEVM)) {
		t.Errorf("error does not name the address family: %v", err)
	}
}

func TestRunStopsOnCancelledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	start := time.Now()
	res, err := Run(ctx, Request{Address: "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	// A dead context must not reach the network at all.
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("Run took %v with an already cancelled context", elapsed)
	}
	if !res.Partial() {
		t.Error("a cancelled run was not reported as partial")
	}
}

func TestResponseSlicesAreNeverNil(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res, err := Run(ctx, Request{Address: "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	// The browser front end calls .map on each of these. A null would be a
	// runtime error in the page rather than an empty table.
	if res.Transfers == nil {
		t.Error("Transfers is nil")
	}
	if res.Failures == nil {
		t.Error("Failures is nil")
	}
	if res.Skipped == nil {
		t.Error("Skipped is nil")
	}
	if res.Report.Tokens == nil || res.Report.TopCounterparties == nil {
		t.Error("report slices are nil")
	}
}

func TestWithDefaults(t *testing.T) {
	t.Parallel()

	got := Request{}.withDefaults()

	if got.Limit != DefaultLimit {
		t.Errorf("Limit = %d, want %d", got.Limit, DefaultLimit)
	}
	if got.TopN != metrics.DefaultTopN {
		t.Errorf("TopN = %d, want %d", got.TopN, metrics.DefaultTopN)
	}
	if got.Timeout != DefaultTimeout {
		t.Errorf("Timeout = %v, want %v", got.Timeout, DefaultTimeout)
	}
	if got.RPS != DefaultRPS {
		t.Errorf("RPS = %d, want %d", got.RPS, DefaultRPS)
	}
}

func TestWithDefaultsKeepsExplicitValues(t *testing.T) {
	t.Parallel()

	in := Request{Limit: 7, TopN: 3, Timeout: time.Second, RPS: 1}
	got := in.withDefaults()

	if got.Limit != 7 || got.TopN != 3 || got.Timeout != time.Second || got.RPS != 1 {
		t.Errorf("defaults overwrote explicit values: %+v", got)
	}
}
