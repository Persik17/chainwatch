package registry

import (
	"strings"
	"testing"

	"github.com/Persik17/chainwatch/internal/addr"
)

func parse(t *testing.T, s string) addr.Address {
	t.Helper()
	a, err := addr.Parse(s)
	if err != nil {
		t.Fatalf("Parse(%q): %v", s, err)
	}
	return a
}

func TestBuildTronNeedsNoKey(t *testing.T) {
	t.Parallel()

	set, err := Build(parse(t, "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"), Config{})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	defer set.Close()

	if len(set.Providers) != 1 {
		t.Fatalf("got %d providers, want 1", len(set.Providers))
	}
	// TronGrid answers anonymous requests, just more slowly. Requiring a key
	// would make the tool useless out of the box on the chain most of the
	// stablecoin volume is on.
	if set.Providers[0].Name() != "trongrid" {
		t.Errorf("provider = %q", set.Providers[0].Name())
	}
}

func TestBuildEVMNeedsNoKey(t *testing.T) {
	t.Parallel()

	// The point of moving off Etherscan: an EVM address works out of the
	// box, with nothing configured.
	set, err := Build(parse(t, "0xdac17f958d2ee523a2206206994597c13d831ec7"), Config{})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	defer set.Close()

	if len(set.Providers) != 1 {
		t.Fatalf("got %d providers, want 1", len(set.Providers))
	}
	if set.Providers[0].Name() != "blockscout:ethereum" {
		t.Errorf("provider = %q", set.Providers[0].Name())
	}
}

func TestBuildSeveralChains(t *testing.T) {
	t.Parallel()

	set, err := Build(parse(t, "0xdac17f958d2ee523a2206206994597c13d831ec7"), Config{
		Chains: []string{"ethereum", "optimism", "scroll"},
	})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	defer set.Close()

	if len(set.Providers) != 3 {
		t.Fatalf("got %d providers, want 3", len(set.Providers))
	}
	want := []string{"ETH", "OP", "SCRL"}
	for i, w := range want {
		if set.Providers[i].Chain() != w {
			t.Errorf("provider %d chain = %q, want %q", i, set.Providers[i].Chain(), w)
		}
	}
}

func TestBuildReportsUnknownChain(t *testing.T) {
	t.Parallel()

	set, err := Build(parse(t, "0xdac17f958d2ee523a2206206994597c13d831ec7"), Config{
		Chains: []string{"ethereum", "solana"},
	})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	defer set.Close()

	if len(set.Skipped) != 1 {
		t.Fatalf("got %d skips, want 1", len(set.Skipped))
	}
	if !strings.Contains(set.Skipped[0].Reason, "unknown chain") {
		t.Errorf("skip reason = %q", set.Skipped[0].Reason)
	}
	if len(set.Providers) != 1 {
		t.Errorf("got %d providers, want 1", len(set.Providers))
	}
}

func TestBuildDefaultsToEthereumOnly(t *testing.T) {
	t.Parallel()

	set, err := Build(parse(t, "0xdac17f958d2ee523a2206206994597c13d831ec7"), Config{})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	defer set.Close()

	if len(set.Providers) != 1 || set.Providers[0].Chain() != "ETH" {
		t.Errorf("default chain set = %v", set.Providers)
	}
}

func TestSetCloseIsIdempotent(t *testing.T) {
	t.Parallel()

	set, err := Build(parse(t, "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"), Config{})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	set.Close()
	set.Close()

	var zero Set
	zero.Close() // must not panic on a value that was never built
}
