package render

import (
	"bytes"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/Persik17/chainwatch/internal/collect"
	"github.com/Persik17/chainwatch/internal/core"
	"github.com/Persik17/chainwatch/internal/metrics"
)

var at = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func sample() ([]core.Transfer, metrics.Report) {
	mk := func(to, units string, minutesAgo int) core.Transfer {
		n, _ := new(big.Int).SetString(units, 10)
		amt := core.NewAmount(n, 6, "USDT")
		return core.Transfer{
			Chain:        "TRON",
			TxHash:       "3f8c1a0b7d6e5c4b3a29180f7e6d5c4b",
			Timestamp:    at.Add(-time.Duration(minutesAgo) * time.Minute),
			Counterparty: to,
			Direction:    core.DirectionOut,
			Token:        core.Token{Symbol: "USDT", Contract: "TR7usdt", Decimals: 6},
			Amount:       amt,
			AmountText:   amt.String(),
		}
	}
	ts := []core.Transfer{
		mk("TJRabPrwbZy45sbavfcjinPJC18kjpRTv8", "25000000000", 10),
		mk("TJRabPrwbZy45sbavfcjinPJC18kjpRTv8", "5000000000", 90),
		mk("TLa2f6VPqDgRE67v1736s7bJ8Ray5wYjU7", "1234567", 300),
	}
	return ts, metrics.Compute("TNPeeaaFB7K9cmo4uQpcSSTvxSLwGUyvRK", ts, at, metrics.Options{})
}

func TestReportPlainHasNoEscapeCodes(t *testing.T) {
	t.Parallel()

	ts, rep := sample()
	var buf bytes.Buffer
	Report(&buf, rep, ts, nil, NewStyle(false))

	// Redirecting into a file must not fill it with escape sequences.
	if strings.Contains(buf.String(), "\x1b[") {
		t.Error("plain output contains ANSI escape codes")
	}
}

func TestReportStyledUsesOnlyBoldAndDim(t *testing.T) {
	t.Parallel()

	ts, rep := sample()
	var buf bytes.Buffer
	Report(&buf, rep, ts, nil, NewStyle(true))

	out := buf.String()
	if !strings.Contains(out, ansiBold) || !strings.Contains(out, ansiDim) {
		t.Error("styled output used neither bold nor dim")
	}
	// Monochrome is the point. Any colour code is a bug.
	for _, forbidden := range []string{"\x1b[3", "\x1b[4", "\x1b[9"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("output contains a colour sequence %q", forbidden)
		}
	}
}

func TestReportContainsTheNumbers(t *testing.T) {
	t.Parallel()

	ts, rep := sample()
	var buf bytes.Buffer
	Report(&buf, rep, ts, nil, NewStyle(false))
	out := buf.String()

	for _, want := range []string{
		"TNPeeaaFB7K9cmo4uQpcSSTvxSLwGUyvRK", // address in full
		"TOKENS",
		"USDT",
		"30 001.234567", // total, grouped and exact
		"TOP DESTINATIONS",
		"SIGNALS",
		"RECENT",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q\n%s", want, out)
		}
	}
}

func TestReportEmptySaysSo(t *testing.T) {
	t.Parallel()

	rep := metrics.Compute("T1", nil, at, metrics.Options{})
	var buf bytes.Buffer
	Report(&buf, rep, nil, nil, NewStyle(false))

	if !strings.Contains(buf.String(), "No outgoing transfers") {
		t.Errorf("empty report did not say it was empty:\n%s", buf.String())
	}
}

func TestReportWarnsWhenPartial(t *testing.T) {
	t.Parallel()

	ts, rep := sample()
	failures := []collect.Failure{
		{Provider: "etherscan:bsc", Chain: "BSC", Error: "paid tier required"},
	}

	var buf bytes.Buffer
	Report(&buf, rep, ts, failures, NewStyle(false))
	out := buf.String()

	// A total built from two chains out of three is a different number than
	// one built from three. The reader has to be told which they have.
	if !strings.Contains(out, "INCOMPLETE") {
		t.Error("partial report is not labelled incomplete")
	}
	if !strings.Contains(out, "paid tier required") {
		t.Error("the reason a source failed was not shown")
	}
}

func TestTableAlignsOnRunesNotBytes(t *testing.T) {
	t.Parallel()

	tbl := &table{cols: []column{{title: "address"}, {title: "n", right: true}}}
	tbl.add("TR7NHq…jLj6t", "7")    // ellipsis is three bytes, one cell
	tbl.add("0xabcdefabcdef", "12") // pure ASCII, same intended width

	var buf bytes.Buffer
	tbl.render(&buf, NewStyle(false), "")

	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3", len(lines))
	}
	// Measured in runes the rows line up; measured in bytes the first row
	// would be two cells short.
	if a, b := width(lines[1]), width(lines[2]); a != b {
		t.Errorf("rows have widths %d and %d, they should match", a, b)
	}
}

func TestBar(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		pct   float64
		cells int
		want  int // expected rune count
	}{
		{"full", 100, 10, 10},
		{"half", 50, 10, 5},
		{"zero", 0, 10, 0},
		{"negative", -5, 10, 0},
		{"over hundred is clamped", 150, 10, 10},
		{"no cells", 50, 0, 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := width(bar(tc.pct, tc.cells)); got != tc.want {
				t.Errorf("bar(%v, %d) has %d cells, want %d", tc.pct, tc.cells, got, tc.want)
			}
		})
	}

	// A fraction of a cell still shows something, which is what keeps a 3%
	// share from rendering as an empty row.
	if bar(3, 18) == "" {
		t.Error("a small share rendered as nothing")
	}
}

func TestHumanDuration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   time.Duration
		want string
	}{
		{0, "0m"},
		{-time.Hour, "0m"},
		{30 * time.Second, "30s"},
		{5 * time.Minute, "5m"},
		{90 * time.Minute, "1h 30m"},
		{2 * time.Hour, "2h"},
		{26 * time.Hour, "1d 2h"},
		{48 * time.Hour, "2d"},
		{31 * 24 * time.Hour, "31d"},
	}

	for _, tc := range tests {
		if got := humanDuration(tc.in); got != tc.want {
			t.Errorf("humanDuration(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestStampHandlesZeroTime(t *testing.T) {
	t.Parallel()

	if got := stamp(time.Time{}); got != "—" {
		t.Errorf("stamp(zero) = %q, want an em dash placeholder", got)
	}
}

func TestStyleDisabledIsPassThrough(t *testing.T) {
	t.Parallel()

	s := NewStyle(false)
	if s.Bold("x") != "x" || s.Dim("x") != "x" {
		t.Error("disabled style still wrapped the text")
	}

	on := NewStyle(true)
	if on.Bold("") != "" {
		t.Error("empty string was wrapped in escape codes")
	}
}

func TestSkips(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	Skips(&buf, []Skip{{Provider: "etherscan:bsc", Reason: "paid tier"}}, NewStyle(false))

	out := buf.String()
	if !strings.Contains(out, "etherscan:bsc") || !strings.Contains(out, "paid tier") {
		t.Errorf("skip line is missing detail: %q", out)
	}

	buf.Reset()
	Skips(&buf, nil, NewStyle(false))
	if buf.Len() != 0 {
		t.Errorf("no skips should print nothing, got %q", buf.String())
	}
}
