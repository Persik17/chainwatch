package core

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// ErrBadAmount is returned when a raw value from an explorer is not an integer.
var ErrBadAmount = errors.New("amount: value is not an integer")

// Amount is a token amount in minor units, exactly as the chain reports it.
//
// Float never touches money here. An explorer sends "1000000" and six
// decimals; that stays a big.Int until the moment it is printed, so no
// rounding happens anywhere in between. The only place a ratio is taken is
// Share, and that result is a presentation number, never an amount.
type Amount struct {
	raw      *big.Int
	decimals int32
	symbol   string
}

// NewAmount builds an Amount from minor units. A nil raw is treated as zero.
func NewAmount(raw *big.Int, decimals int32, symbol string) Amount {
	if raw == nil {
		raw = new(big.Int)
	}
	return Amount{raw: new(big.Int).Set(raw), decimals: decimals, symbol: symbol}
}

// ParseAmount reads minor units from the decimal string an explorer returns.
func ParseAmount(s string, decimals int32, symbol string) (Amount, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Amount{}, fmt.Errorf("%w: empty", ErrBadAmount)
	}
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return Amount{}, fmt.Errorf("%w: %q", ErrBadAmount, s)
	}
	return Amount{raw: n, decimals: decimals, symbol: symbol}, nil
}

// Zero returns an empty amount carrying the same token as a.
func (a Amount) Zero() Amount {
	return Amount{raw: new(big.Int), decimals: a.decimals, symbol: a.symbol}
}

// Raw exposes a copy of the underlying minor units.
func (a Amount) Raw() *big.Int {
	if a.raw == nil {
		return new(big.Int)
	}
	return new(big.Int).Set(a.raw)
}

// Decimals is how many minor units make one whole token.
func (a Amount) Decimals() int32 { return a.decimals }

// Symbol is the ticker the explorer reported, may be empty.
func (a Amount) Symbol() string { return a.symbol }

// IsZero reports whether the amount holds nothing.
func (a Amount) IsZero() bool { return a.raw == nil || a.raw.Sign() == 0 }

// Cmp compares two amounts of the same token the way big.Int.Cmp does.
func (a Amount) Cmp(b Amount) int { return a.Raw().Cmp(b.Raw()) }

// Add returns a+b. The receiver's token metadata wins, so callers must only
// add amounts of the same token; Report groups by token before summing.
func (a Amount) Add(b Amount) Amount {
	return Amount{
		raw:      new(big.Int).Add(a.Raw(), b.Raw()),
		decimals: a.decimals,
		symbol:   a.symbol,
	}
}

// Share returns a/total as a percentage, rounded to two places. It is for
// display only, which is why it is the one place a ratio is taken at all.
func (a Amount) Share(total Amount) float64 {
	t := total.Raw()
	if t.Sign() == 0 {
		return 0
	}
	q := new(big.Rat).SetFrac(a.Raw(), t)
	f, _ := q.Float64()
	return f * 100
}

// IsRound reports whether the amount is a whole multiple of 10^n tokens.
// Payouts that are suspiciously round are worth a second look, so this feeds
// the metrics rather than the formatting.
func (a Amount) IsRound(n int32) bool {
	if a.IsZero() {
		return false
	}
	exp := a.decimals + n
	if exp <= 0 {
		return true
	}
	unit := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(exp)), nil)
	return new(big.Int).Mod(a.Raw(), unit).Sign() == 0
}

// String renders the amount as a plain decimal, without separators and
// without trailing zeros in the fraction. It is the machine form: it is what
// goes into JSON, and it round-trips through any decimal parser. Separators
// are a presentation concern and live in the renderer.
func (a Amount) String() string {
	if a.raw == nil {
		return "0"
	}
	neg := a.raw.Sign() < 0
	digits := new(big.Int).Abs(a.raw).String()

	var out string
	if d := int(a.decimals); d <= 0 {
		out = digits
	} else {
		if len(digits) <= d {
			digits = strings.Repeat("0", d-len(digits)+1) + digits
		}
		whole := digits[:len(digits)-d]
		frac := strings.TrimRight(digits[len(digits)-d:], "0")
		if frac == "" {
			out = whole
		} else {
			out = whole + "." + frac
		}
	}
	if neg {
		out = "-" + out
	}
	return out
}

// Pretty renders the amount for a terminal, with a thin gap every three
// digits in the integer part.
func (a Amount) Pretty() string {
	s := a.String()
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")

	whole, frac, hasFrac := strings.Cut(s, ".")
	out := group(whole)
	if hasFrac {
		out += "." + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

// Format renders the amount followed by its symbol, when it has one.
func (a Amount) Format() string {
	if a.symbol == "" {
		return a.String()
	}
	return a.String() + " " + a.symbol
}

// group inserts a thin gap every three digits, counting from the right.
func group(s string) string {
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	lead := len(s) % 3
	if lead > 0 {
		b.WriteString(s[:lead])
	}
	for i := lead; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}
