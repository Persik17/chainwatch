package metrics

import (
	"math/big"
	"testing"
	"time"

	"github.com/Persik17/chainwatch/internal/core"
)

var base = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// tx is a terse builder so the tests read as data, not as setup.
func tx(minutesAgo int, to, symbol, contract string, units string, decimals int32) core.Transfer {
	n, _ := new(big.Int).SetString(units, 10)
	amt := core.NewAmount(n, decimals, symbol)
	return core.Transfer{
		Chain:        "TRON",
		TxHash:       to + units,
		Timestamp:    base.Add(-time.Duration(minutesAgo) * time.Minute),
		Counterparty: to,
		Direction:    core.DirectionOut,
		Token:        core.Token{Symbol: symbol, Contract: contract, Decimals: decimals},
		Amount:       amt,
		AmountText:   amt.String(),
	}
}

func usdt(minutesAgo int, to string, units string) core.Transfer {
	return tx(minutesAgo, to, "USDT", "TR7usdt", units, 6)
}

func TestComputeEmptyIsSafe(t *testing.T) {
	t.Parallel()

	got := Compute("T1", nil, base, Options{})

	if got.Transfers != 0 {
		t.Errorf("Transfers = %d, want 0", got.Transfers)
	}
	// Nil slices marshal to null and break a JSON consumer that expects an
	// array, so an empty report must still carry empty slices.
	if got.Tokens == nil || got.TopCounterparties == nil {
		t.Error("empty report has nil slices")
	}
	if got.Burst.Window != DefaultBurstWindow {
		t.Errorf("Burst.Window = %v, want the default", got.Burst.Window)
	}
}

func TestComputeTotalsPerToken(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		usdt(10, "TA", "1000000"),                               // 1
		usdt(20, "TB", "2500000"),                               // 2.5
		tx(30, "TC", "DAI", "0xdai", "3000000000000000000", 18), // 3
	}

	got := Compute("T1", in, base, Options{})

	if len(got.Tokens) != 2 {
		t.Fatalf("got %d tokens, want 2", len(got.Tokens))
	}
	// USDT has two transfers to DAI's one, so it leads and is dominant.
	if got.Tokens[0].Token.Symbol != "USDT" {
		t.Errorf("first token = %q, want USDT", got.Tokens[0].Token.Symbol)
	}
	// Total carries the number only: the symbol lives in Token, so a
	// renderer that already has a token column does not print it twice.
	if got.Tokens[0].Total != "3.5" {
		t.Errorf("USDT total = %q, want \"3.5\"", got.Tokens[0].Total)
	}
	if got.Tokens[1].Total != "3" {
		t.Errorf("DAI total = %q, want \"3\"", got.Tokens[1].Total)
	}
	if got.DominantToken.Symbol != "USDT" {
		t.Errorf("dominant token = %q, want USDT", got.DominantToken.Symbol)
	}
}

func TestComputeNeverMixesTokens(t *testing.T) {
	t.Parallel()

	// 1 USDT at six decimals and 1 DAI at eighteen. Summing the raw values
	// would give a nonsense number that still looks like a number.
	in := []core.Transfer{
		usdt(10, "TA", "1000000"),
		tx(20, "TB", "DAI", "0xdai", "1000000000000000000", 18),
	}

	got := Compute("T1", in, base, Options{})

	for _, ts := range got.Tokens {
		if ts.Count != 1 {
			t.Errorf("%s count = %d, want 1", ts.Token.Symbol, ts.Count)
		}
		// One USDT at six decimals and one DAI at eighteen both read as
		// "1". Summing the raw minor units would have given 1000000000001.
		if ts.Total != "1" {
			t.Errorf("%s total = %q, want \"1\"", ts.Token.Symbol, ts.Total)
		}
	}
}

func TestComputeLargestAndMedian(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		usdt(10, "TA", "1000000"), // 1
		usdt(20, "TB", "9000000"), // 9
		usdt(30, "TC", "5000000"), // 5
		usdt(40, "TD", "2000000"), // 2
	}

	got := Compute("T1", in, base, Options{})
	st := got.Tokens[0]

	if st.Largest != "9" {
		t.Errorf("largest = %q, want \"9\"", st.Largest)
	}
	// Four values: 1, 2, 5, 9. Lower middle is 2, an amount that actually
	// moved, rather than the 3.5 an average of the middle pair would invent.
	if st.Median != "2" {
		t.Errorf("median = %q, want \"2\"", st.Median)
	}
}

func TestComputeCounterpartyShares(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		usdt(10, "TA", "7000000"), // 7
		usdt(20, "TA", "1000000"), // 1, same destination
		usdt(30, "TB", "2000000"), // 2
	}

	got := Compute("T1", in, base, Options{})

	if got.UniqueCounterparties != 2 {
		t.Errorf("unique counterparties = %d, want 2", got.UniqueCounterparties)
	}
	if len(got.TopCounterparties) != 2 {
		t.Fatalf("got %d counterparties, want 2", len(got.TopCounterparties))
	}

	top := got.TopCounterparties[0]
	if top.Address != "TA" {
		t.Errorf("top counterparty = %q, want TA", top.Address)
	}
	if top.Count != 2 {
		t.Errorf("TA count = %d, want 2", top.Count)
	}
	if top.Total != "8" {
		t.Errorf("TA total = %q, want \"8\"", top.Total)
	}
	if top.SharePct < 79.9 || top.SharePct > 80.1 {
		t.Errorf("TA share = %v, want about 80", top.SharePct)
	}
	if got.Top1SharePct < 79.9 || got.Top1SharePct > 80.1 {
		t.Errorf("Top1SharePct = %v, want about 80", got.Top1SharePct)
	}
	if got.Top5SharePct < 99.9 || got.Top5SharePct > 100.1 {
		t.Errorf("Top5SharePct = %v, want about 100", got.Top5SharePct)
	}
}

func TestComputeTopNLimitsTheListNotTheShares(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		usdt(10, "TA", "5000000"),
		usdt(20, "TB", "3000000"),
		usdt(30, "TC", "2000000"),
	}

	got := Compute("T1", in, base, Options{TopN: 1})

	if len(got.TopCounterparties) != 1 {
		t.Errorf("got %d counterparties, want 1", len(got.TopCounterparties))
	}
	// Top5 must still see everyone, otherwise concentration would depend on
	// a display setting.
	if got.Top5SharePct < 99.9 {
		t.Errorf("Top5SharePct = %v, want about 100", got.Top5SharePct)
	}
}

func TestComputeCounterpartiesCoverDominantTokenOnly(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		usdt(10, "TA", "1000000"),
		usdt(20, "TB", "1000000"),
		tx(30, "TC", "DAI", "0xdai", "1000000000000000000", 18),
	}

	got := Compute("T1", in, base, Options{})

	// TC only ever received DAI, so it must not appear in a USDT breakdown.
	for _, c := range got.TopCounterparties {
		if c.Address == "TC" {
			t.Error("a DAI-only counterparty appeared in the USDT breakdown")
		}
	}
	// It is still counted as a distinct destination overall.
	if got.UniqueCounterparties != 3 {
		t.Errorf("unique counterparties = %d, want 3", got.UniqueCounterparties)
	}
}

func TestComputeWindow(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		usdt(0, "TA", "1000000"),
		usdt(60, "TB", "1000000"),
		usdt(600, "TC", "1000000"), // nine hours before the previous one
	}

	got := Compute("T1", in, base, Options{})

	if got.Window.Span != 10*time.Hour {
		t.Errorf("span = %v, want 10h", got.Window.Span)
	}
	if got.Window.LongestGap != 9*time.Hour {
		t.Errorf("longest gap = %v, want 9h", got.Window.LongestGap)
	}
	if !got.Window.First.Equal(base.Add(-600 * time.Minute)) {
		t.Errorf("first = %v", got.Window.First)
	}
	if !got.Window.Last.Equal(base) {
		t.Errorf("last = %v", got.Window.Last)
	}
}

func TestComputeBurst(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		usdt(500, "TA", "1000000"),
		// four within ten minutes
		usdt(100, "TB", "1000000"),
		usdt(97, "TC", "1000000"),
		usdt(95, "TD", "1000000"),
		usdt(92, "TE", "1000000"),
		usdt(5, "TF", "1000000"),
	}

	got := Compute("T1", in, base, Options{BurstWindow: 15 * time.Minute})

	if got.Burst.Count != 4 {
		t.Errorf("burst count = %d, want 4", got.Burst.Count)
	}
	if !got.Burst.StartedAt.Equal(base.Add(-100 * time.Minute)) {
		t.Errorf("burst started at %v", got.Burst.StartedAt)
	}
	if got.Burst.Window != 15*time.Minute {
		t.Errorf("burst window = %v, want 15m", got.Burst.Window)
	}
}

func TestComputeBurstSingleTransfer(t *testing.T) {
	t.Parallel()

	got := Compute("T1", []core.Transfer{usdt(5, "TA", "1000000")}, base, Options{})
	if got.Burst.Count != 1 {
		t.Errorf("burst count = %d, want 1", got.Burst.Count)
	}
}

func TestComputeRoundAmounts(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		usdt(10, "TA", "1000000"),  // 1, round
		usdt(20, "TB", "50000000"), // 50, round
		usdt(30, "TC", "1234567"),  // 1.234567, not round
		usdt(40, "TD", "999999"),   // 0.999999, not round
	}

	got := Compute("T1", in, base, Options{})

	if got.RoundAmounts != 2 {
		t.Errorf("round amounts = %d, want 2", got.RoundAmounts)
	}
	if got.RoundAmountPct < 49.9 || got.RoundAmountPct > 50.1 {
		t.Errorf("round pct = %v, want 50", got.RoundAmountPct)
	}
}

func TestComputeDoesNotMutateInput(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		usdt(10, "TA", "1000000"),
		usdt(500, "TB", "1000000"),
		usdt(100, "TC", "1000000"),
	}
	before := []string{in[0].Counterparty, in[1].Counterparty, in[2].Counterparty}

	_ = Compute("T1", in, base, Options{})

	for i, w := range before {
		if in[i].Counterparty != w {
			t.Fatalf("Compute reordered the caller's slice at %d", i)
		}
	}
}

func TestComputeIsDeterministic(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{
		usdt(10, "TA", "1000000"),
		usdt(10, "TB", "1000000"), // identical timestamps and amounts
		usdt(10, "TC", "1000000"),
	}

	first := Compute("T1", in, base, Options{})
	for i := 0; i < 20; i++ {
		got := Compute("T1", in, base, Options{})
		if got.TopCounterparties[0].Address != first.TopCounterparties[0].Address {
			t.Fatal("ties are broken differently between runs")
		}
		if got.DominantToken.Key() != first.DominantToken.Key() {
			t.Fatal("dominant token is not stable between runs")
		}
	}
}

func TestComputeCarriesTheFlowLabel(t *testing.T) {
	t.Parallel()

	in := []core.Transfer{usdt(10, "TA", "1000000")}

	// The renderer titles the whole report from this field. When it was
	// silently dropped the numbers stayed right and every heading lied,
	// which is the worst combination.
	if got := Compute("T1", in, base, Options{Flow: "incoming"}); got.Flow != "incoming" {
		t.Errorf("Flow = %q, want \"incoming\"", got.Flow)
	}
	if got := Compute("T1", in, base, Options{}); got.Flow != "outgoing" {
		t.Errorf("default Flow = %q, want \"outgoing\"", got.Flow)
	}
	if got := Compute("T1", nil, base, Options{Flow: "all"}); got.Flow != "all" {
		t.Errorf("empty report Flow = %q, want \"all\"", got.Flow)
	}
}
