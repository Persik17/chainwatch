package provider

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Persik17/chainwatch/internal/core"
)

// stubProvider is a strategy that returns whatever a test hands it.
type stubProvider struct {
	name      string
	chain     string
	transfers []core.Transfer
	err       error
	delay     time.Duration

	mu       sync.Mutex
	gotOpts  Options
	gotAddr  string
	callsLog int
}

func (s *stubProvider) Name() string  { return s.name }
func (s *stubProvider) Chain() string { return s.chain }

func (s *stubProvider) Transfers(ctx context.Context, address string, opt Options) ([]core.Transfer, error) {
	s.mu.Lock()
	s.gotOpts, s.gotAddr = opt, address
	s.callsLog++
	s.mu.Unlock()

	if s.delay > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(s.delay):
		}
	}
	if s.err != nil {
		return nil, s.err
	}
	return s.transfers, nil
}

func (s *stubProvider) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.callsLog
}

func amount(t *testing.T, raw string) core.Amount {
	t.Helper()
	n, ok := new(big.Int).SetString(raw, 10)
	if !ok {
		t.Fatalf("bad test amount %q", raw)
	}
	return core.NewAmount(n, 6, "USDT")
}

func transfer(t *testing.T, hash string, ago time.Duration, contract string, dir core.Direction) core.Transfer {
	t.Helper()
	return core.Transfer{
		TxHash:    hash,
		Timestamp: time.Now().Add(-ago),
		Direction: dir,
		Token:     core.Token{Symbol: "USDT", Contract: contract, Decimals: 6},
		Amount:    amount(t, "1000000"),
	}
}

func TestFilterKeepsOnlyOutgoing(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		transfer(t, "out1", time.Hour, "0xaaa", core.DirectionOut),
		transfer(t, "in1", time.Hour, "0xaaa", core.DirectionIn),
		transfer(t, "out2", 2*time.Hour, "0xaaa", core.DirectionOut),
	}

	got := Filter(in, Options{})
	if len(got) != 2 {
		t.Fatalf("got %d transfers, want 2", len(got))
	}
	for _, tr := range got {
		if tr.Direction != core.DirectionOut {
			t.Errorf("incoming transfer %q survived the filter", tr.TxHash)
		}
	}
}

func TestFilterSince(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		transfer(t, "recent", time.Hour, "0xaaa", core.DirectionOut),
		transfer(t, "old", 72*time.Hour, "0xaaa", core.DirectionOut),
	}

	got := Filter(in, Options{Since: time.Now().Add(-24 * time.Hour)})
	if len(got) != 1 || got[0].TxHash != "recent" {
		t.Errorf("got %+v, want only the recent transfer", hashes(got))
	}
}

func TestFilterContractsIsCaseInsensitive(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		transfer(t, "usdt", time.Hour, "0xdAC17F958D2ee523a2206206994597C13D831ec7", core.DirectionOut),
		transfer(t, "other", time.Hour, "0x1111111111111111111111111111111111111111", core.DirectionOut),
	}

	got := Filter(in, Options{Contracts: []string{"0xdac17f958d2ee523a2206206994597c13d831ec7"}})
	if len(got) != 1 || got[0].TxHash != "usdt" {
		t.Errorf("got %v, want only usdt", hashes(got))
	}
}

func TestFilterIgnoresBlankContracts(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{transfer(t, "a", time.Hour, "0xaaa", core.DirectionOut)}

	// An empty -token flag must not silently filter everything out.
	if got := Filter(in, Options{Contracts: []string{"", "   "}}); len(got) != 1 {
		t.Errorf("got %d transfers, want 1", len(got))
	}
}

func TestFilterAppliesLimitAfterSorting(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		transfer(t, "oldest", 3*time.Hour, "0xaaa", core.DirectionOut),
		transfer(t, "newest", time.Minute, "0xaaa", core.DirectionOut),
		transfer(t, "middle", time.Hour, "0xaaa", core.DirectionOut),
	}

	// The limit must cut the oldest, not whatever the explorer sent last.
	got := Filter(in, Options{Limit: 2})
	if len(got) != 2 {
		t.Fatalf("got %d transfers, want 2", len(got))
	}
	if got[0].TxHash != "newest" || got[1].TxHash != "middle" {
		t.Errorf("got %v, want [newest middle]", hashes(got))
	}
}

func TestFilterReturnsEmptyNotNil(t *testing.T) {
	t.Parallel()

	if got := Filter(nil, Options{}); got == nil {
		t.Error("Filter returned nil; callers range over this and marshal it to JSON")
	}
}

func TestWithClientSideFilterNormalizesStrategies(t *testing.T) {
	t.Parallel()

	// A strategy that ignores the options entirely, the way tokentx does.
	raw := &stubProvider{
		name: "sloppy",
		transfers: []core.Transfer{
			transfer(t, "out", time.Hour, "0xaaa", core.DirectionOut),
			transfer(t, "in", time.Hour, "0xaaa", core.DirectionIn),
			transfer(t, "old", 90*24*time.Hour, "0xaaa", core.DirectionOut),
		},
	}

	wrapped := WithClientSideFilter(raw)
	got, err := wrapped.Transfers(context.Background(), "0xabc", Options{
		Since: time.Now().Add(-24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}
	if len(got) != 1 || got[0].TxHash != "out" {
		t.Errorf("got %v, want [out]", hashes(got))
	}
}

func TestWithClientSideFilterPassesErrorsThrough(t *testing.T) {
	t.Parallel()

	want := errors.New("explorer down")
	wrapped := WithClientSideFilter(&stubProvider{name: "x", err: want})

	if _, err := wrapped.Transfers(context.Background(), "0xabc", Options{}); !errors.Is(err, want) {
		t.Errorf("error = %v, want %v", err, want)
	}
}

func TestWithTimeoutBoundsOneStrategy(t *testing.T) {
	t.Parallel()

	slow := &stubProvider{name: "slow", delay: time.Second}
	wrapped := WithTimeout(slow, 30*time.Millisecond)

	start := time.Now()
	_, err := wrapped.Transfers(context.Background(), "0xabc", Options{})

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("took %v, the per-provider deadline did not apply", elapsed)
	}
}

func TestWithTimeoutZeroIsPassThrough(t *testing.T) {
	t.Parallel()

	p := &stubProvider{name: "p"}
	if got := WithTimeout(p, 0); got != Provider(p) {
		t.Error("WithTimeout(p, 0) wrapped the provider anyway")
	}
}

type spyLogger struct {
	mu    sync.Mutex
	lines []string
}

func (s *spyLogger) Printf(format string, v ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = append(s.lines, fmt.Sprintf(format, v...))
}

func (s *spyLogger) joined() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.lines, "\n")
}

func TestWithLoggingReportsBothOutcomes(t *testing.T) {
	t.Parallel()

	ok := &spyLogger{}
	p := WithLogging(&stubProvider{
		name:      "trongrid",
		transfers: []core.Transfer{transfer(t, "a", time.Hour, "0xaaa", core.DirectionOut)},
	}, ok)
	if _, err := p.Transfers(context.Background(), "T1", Options{}); err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}
	if !strings.Contains(ok.joined(), "trongrid: 1 transfers") {
		t.Errorf("success was not logged: %q", ok.joined())
	}

	bad := &spyLogger{}
	p = WithLogging(&stubProvider{name: "etherscan", err: errors.New("boom")}, bad)
	if _, err := p.Transfers(context.Background(), "0x1", Options{}); err == nil {
		t.Fatal("expected the stub error")
	}
	if !strings.Contains(bad.joined(), "etherscan: failed") {
		t.Errorf("failure was not logged: %q", bad.joined())
	}
}

func TestWithLoggingNilIsPassThrough(t *testing.T) {
	t.Parallel()

	p := &stubProvider{name: "p"}
	if got := WithLogging(p, nil); got != Provider(p) {
		t.Error("WithLogging(p, nil) wrapped the provider anyway")
	}
}

func TestDecorateKeepsIdentity(t *testing.T) {
	t.Parallel()

	raw := &stubProvider{name: "trongrid", chain: "tron"}
	dec := Decorate(raw, time.Second, &spyLogger{})

	// The wrappers must not hide who the strategy is: the table prints these.
	if dec.Name() != "trongrid" {
		t.Errorf("Name() = %q, want \"trongrid\"", dec.Name())
	}
	if dec.Chain() != "tron" {
		t.Errorf("Chain() = %q, want \"tron\"", dec.Chain())
	}
	if _, err := dec.Transfers(context.Background(), "T1", Options{}); err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}
	if raw.calls() != 1 {
		t.Errorf("underlying strategy called %d times, want 1", raw.calls())
	}
}

func hashes(ts []core.Transfer) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.TxHash)
	}
	return out
}

func transferSym(t *testing.T, hash, symbol, contract string) core.Transfer {
	t.Helper()
	tr := transfer(t, hash, time.Hour, contract, core.DirectionOut)
	tr.Token.Symbol = symbol
	return tr
}

func TestFilterBySymbol(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		transferSym(t, "usdt", "USDT", "0xaaa"),
		transferSym(t, "dai", "DAI", "0xbbb"),
	}

	got := Filter(in, Options{Symbols: []string{"usdt"}})
	if len(got) != 1 || got[0].TxHash != "usdt" {
		t.Errorf("got %v, want [usdt]", hashes(got))
	}
}

func TestFilterSymbolAndContractAreOr(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		transferSym(t, "bySymbol", "USDT", "0xaaa"),
		transferSym(t, "byContract", "WETH", "0xbbb"),
		transferSym(t, "neither", "SHIB", "0xccc"),
	}

	// A ticker and an address in the same -token list must both work: the
	// user should not have to know which kind of name a chain prefers.
	got := Filter(in, Options{Symbols: []string{"USDT"}, Contracts: []string{"0xbbb"}})
	if len(got) != 2 {
		t.Fatalf("got %v, want two transfers", hashes(got))
	}
	for _, tr := range got {
		if tr.TxHash == "neither" {
			t.Error("a transfer matching neither filter survived")
		}
	}
}

func TestFilterSymbolMatchIsCaseInsensitive(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{transferSym(t, "a", "usdt", "0xaaa")}

	// Explorers are inconsistent about ticker case, so neither side of the
	// comparison can be trusted to be normalized already.
	if got := Filter(in, Options{Symbols: []string{"USDT"}}); len(got) != 1 {
		t.Errorf("got %d transfers, want 1", len(got))
	}
}

func TestFilterIgnoresBlankSymbols(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{transferSym(t, "a", "USDT", "0xaaa")}

	if got := Filter(in, Options{Symbols: []string{"", "  "}}); len(got) != 1 {
		t.Errorf("got %d transfers, want 1; a blank filter must mean no filter", len(got))
	}
}

func TestFilterDoesNotMatchEmptySymbolAgainstEmptyToken(t *testing.T) {
	t.Parallel()

	// A token with no symbol must not be swept up by a filter whose blank
	// entries were discarded. This is the pair of bugs that cancel out and
	// then stop cancelling out.
	in := []core.Transfer{transferSym(t, "nameless", "", "0xaaa")}

	if got := Filter(in, Options{Symbols: []string{"USDT"}}); len(got) != 0 {
		t.Errorf("got %v, want nothing", hashes(got))
	}
}

func TestParseFlow(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want Flow
		ok   bool
	}{
		{"", FlowOut, true},
		{"out", FlowOut, true},
		{"OUT", FlowOut, true},
		{" outgoing ", FlowOut, true},
		{"from", FlowOut, true},
		{"in", FlowIn, true},
		{"incoming", FlowIn, true},
		{"to", FlowIn, true},
		{"all", FlowAll, true},
		{"both", FlowAll, true},
		{"sideways", FlowOut, false},
	}

	for _, tc := range tests {
		got, ok := ParseFlow(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseFlow(%q) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestFlowLabel(t *testing.T) {
	t.Parallel()

	// The label is printed as a heading, so the zero value has to read as
	// something rather than as an empty string.
	if got := Flow("").Label(); got != "outgoing" {
		t.Errorf("zero Flow label = %q, want \"outgoing\"", got)
	}
	if got := FlowIn.Label(); got != "incoming" {
		t.Errorf("FlowIn label = %q", got)
	}
	if got := FlowAll.Label(); got != "all" {
		t.Errorf("FlowAll label = %q", got)
	}
}

func TestFilterByFlow(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		transfer(t, "out1", time.Hour, "0xaaa", core.DirectionOut),
		transfer(t, "in1", 2*time.Hour, "0xaaa", core.DirectionIn),
		transfer(t, "out2", 3*time.Hour, "0xaaa", core.DirectionOut),
	}

	tests := []struct {
		name string
		flow Flow
		want []string
	}{
		{"zero value keeps outgoing", Flow(""), []string{"out1", "out2"}},
		{"out", FlowOut, []string{"out1", "out2"}},
		{"in", FlowIn, []string{"in1"}},
		{"all", FlowAll, []string{"out1", "in1", "out2"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := hashes(Filter(in, Options{Flow: tc.flow}))
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}
