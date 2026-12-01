package core

import (
	"testing"
	"time"
)

func TestSortByTimeDescIsStableOnTies(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	in := []Transfer{
		{TxHash: "aaa", Timestamp: at},
		{TxHash: "ccc", Timestamp: at.Add(time.Hour)},
		{TxHash: "bbb", Timestamp: at},
	}

	SortByTimeDesc(in)

	want := []string{"ccc", "bbb", "aaa"}
	for i, w := range want {
		if in[i].TxHash != w {
			t.Fatalf("position %d = %q, want %q", i, in[i].TxHash, w)
		}
	}
}

func TestTokenKeyPrefersContract(t *testing.T) {
	t.Parallel()

	// Two chains both call it USDT. Only the contract tells them apart.
	tron := Token{Symbol: "USDT", Contract: "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"}
	eth := Token{Symbol: "USDT", Contract: "0xdAC17F958D2ee523a2206206994597C13D831ec7"}

	if tron.Key() == eth.Key() {
		t.Error("tokens on different chains collapsed into one key")
	}

	// And the same contract in different letter case is one token.
	lower := Token{Symbol: "USDT", Contract: "0xdac17f958d2ee523a2206206994597c13d831ec7"}
	if eth.Key() != lower.Key() {
		t.Error("same contract in different case produced different keys")
	}
}

func TestTokenKeyFallsBackToSymbol(t *testing.T) {
	t.Parallel()

	a := Token{Symbol: "usdt"}
	b := Token{Symbol: "USDT"}
	if a.Key() != b.Key() {
		t.Error("symbol fallback should be case insensitive")
	}
}

func TestShortening(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		fn   func(string) string
		in   string
		want string
	}{
		{"hash is trimmed", ShortHash, "0x1234567890abcdef1234567890abcdef", "123456…cdef"},
		{"short hash is kept", ShortHash, "0xabc", "abc"},
		{"address is trimmed", ShortAddr, "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t", "TR7NHqj…jLj6t"},
		{"short address is kept", ShortAddr, "T1234", "T1234"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := tc.fn(tc.in); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
