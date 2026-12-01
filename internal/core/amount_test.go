package core

import (
	"math/big"
	"strconv"
	"strings"
	"testing"
)

func TestParseAmountString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		raw      string
		decimals int32
		want     string
	}{
		{"whole usdt", "1000000", 6, "1"},
		{"fraction trimmed", "1500000", 6, "1.5"},
		{"sub unit", "1", 6, "0.000001"},
		{"zero", "0", 6, "0"},
		{"below one", "500000", 6, "0.5"},
		{"no separators in the machine form", "1234567000000", 6, "1234567"},
		{"mixed", "1234567890123", 6, "1234567.890123"},
		{"no decimals", "4200", 0, "4200"},
		{"eighteen decimals", "1000000000000000000", 18, "1"},
		{"eighteen decimals dust", "1", 18, "0.000000000000000001"},
		{"negative", "-2500000", 6, "-2.5"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			a, err := ParseAmount(tc.raw, tc.decimals, "USDT")
			if err != nil {
				t.Fatalf("ParseAmount(%q) returned error: %v", tc.raw, err)
			}
			if got := a.String(); got != tc.want {
				t.Errorf("String() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseAmountRejectsNonIntegers(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{"", "   ", "1.5", "abc", "0x10", "1e6"} {
		if _, err := ParseAmount(raw, 6, "USDT"); err == nil {
			t.Errorf("ParseAmount(%q) accepted a non-integer", raw)
		}
	}
}

func TestAmountAddKeepsPrecision(t *testing.T) {
	t.Parallel()

	// 0.1 + 0.2 is the classic float trap. In minor units it is exact.
	a, _ := ParseAmount("100000", 6, "USDT")
	b, _ := ParseAmount("200000", 6, "USDT")

	if got := a.Add(b).String(); got != "0.3" {
		t.Errorf("0.1 + 0.2 = %q, want \"0.3\"", got)
	}
}

func TestAmountAddLargeValues(t *testing.T) {
	t.Parallel()

	// Beyond what an int64 of minor units could hold.
	huge := new(big.Int)
	huge.SetString("123456789012345678901234567890", 10)

	a := NewAmount(huge, 18, "ETH")
	sum := a.Add(a)

	want := new(big.Int).Mul(huge, big.NewInt(2))
	if sum.Raw().Cmp(want) != 0 {
		t.Errorf("Add() = %s, want %s", sum.Raw(), want)
	}
}

func TestAmountShare(t *testing.T) {
	t.Parallel()

	total, _ := ParseAmount("1000000", 6, "USDT")
	part, _ := ParseAmount("250000", 6, "USDT")

	if got := part.Share(total); got < 24.99 || got > 25.01 {
		t.Errorf("Share() = %v, want about 25", got)
	}
	if got := part.Share(total.Zero()); got != 0 {
		t.Errorf("Share() of zero total = %v, want 0", got)
	}
}

func TestAmountIsRound(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		pow  int32
		want bool
	}{
		{"1000 usdt is round to thousands", "1000000000", 3, true},
		{"1500 usdt is not round to thousands", "1500000000", 3, false},
		{"1500 usdt is round to hundreds", "1500000000", 2, true},
		{"whole token", "5000000", 0, true},
		{"dust is not round", "1", 0, false},
		{"zero is never round", "0", 0, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			a, _ := ParseAmount(tc.raw, 6, "USDT")
			if got := a.IsRound(tc.pow); got != tc.want {
				t.Errorf("IsRound(%d) = %v, want %v", tc.pow, got, tc.want)
			}
		})
	}
}

func TestZeroValueAmountIsUsable(t *testing.T) {
	t.Parallel()

	// A Transfer built by a provider that failed mid-parse must not panic a
	// renderer downstream.
	var a Amount
	if !a.IsZero() {
		t.Error("zero value should report IsZero")
	}
	if got := a.String(); got != "0" {
		t.Errorf("String() = %q, want \"0\"", got)
	}
	if got := a.Format(); got != "0" {
		t.Errorf("Format() = %q, want \"0\"", got)
	}
	if a.Raw() == nil {
		t.Error("Raw() must never return nil")
	}
}

func TestAmountFormatAddsSymbol(t *testing.T) {
	t.Parallel()

	a, _ := ParseAmount("2500000", 6, "USDT")
	if got := a.Format(); got != "2.5 USDT" {
		t.Errorf("Format() = %q, want \"2.5 USDT\"", got)
	}

	b, _ := ParseAmount("2500000", 6, "")
	if got := b.Format(); got != "2.5" {
		t.Errorf("Format() without symbol = %q, want \"2.5\"", got)
	}
}

func TestAmountPrettyGroupsDigits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		raw  string
		want string
	}{
		{"1234567000000", "1 234 567"},
		{"1234567890123", "1 234 567.890123"},
		{"1000000", "1"},
		{"100000", "0.1"},
		{"-1234567000000", "-1 234 567"},
		{"56244438645000", "56 244 438.645"},
	}

	for _, tc := range tests {
		a, err := ParseAmount(tc.raw, 6, "USDT")
		if err != nil {
			t.Fatalf("ParseAmount(%q): %v", tc.raw, err)
		}
		if got := a.Pretty(); got != tc.want {
			t.Errorf("Pretty(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestStringIsMachineParseable(t *testing.T) {
	t.Parallel()

	// The JSON form has to survive a round trip through a decimal parser.
	// A thousands separator would break every consumer downstream.
	a, _ := ParseAmount("56244438645000", 6, "USDT")
	s := a.String()

	if strings.ContainsAny(s, " ,") {
		t.Errorf("String() = %q, it contains a separator", s)
	}
	if _, err := strconv.ParseFloat(s, 64); err != nil {
		t.Errorf("String() = %q is not parseable: %v", s, err)
	}
}
