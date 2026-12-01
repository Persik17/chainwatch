package blockscout

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Persik17/chainwatch/internal/core"
)

// response is the v2 envelope. Pagination is a cursor rather than a page
// number, and this tool fetches one page, so it is read but not followed.
type response struct {
	Items          []tokenTransfer `json:"items"`
	NextPageParams json.RawMessage `json:"next_page_params"`
}

// party is an address as v2 returns it: an object, not a string, carrying
// the explorer's own labels alongside the hash.
type party struct {
	Hash       string `json:"hash"`
	IsContract bool   `json:"is_contract"`
	IsScam     bool   `json:"is_scam"`
}

// token is the asset. Both decimals and symbol are nullable, which is the
// detail that shapes the whole adapter: an unverified or airdropped contract
// has no metadata, and an amount without decimals cannot be denominated.
type token struct {
	AddressHash string  `json:"address_hash"`
	Symbol      *string `json:"symbol"`
	Name        *string `json:"name"`
	Decimals    *string `json:"decimals"`
	Type        string  `json:"type"`
}

// total holds the raw value. Its own decimals field repeats the token's and
// is nullable the same way, so the token is the source of truth and this is
// only a fallback.
type total struct {
	Value    string  `json:"value"`
	Decimals *string `json:"decimals"`
}

type tokenTransfer struct {
	BlockNumber     int64     `json:"block_number"`
	TransactionHash string    `json:"transaction_hash"`
	Timestamp       time.Time `json:"timestamp"`
	From            party     `json:"from"`
	To              party     `json:"to"`
	Token           token     `json:"token"`
	TokenType       string    `json:"token_type"`
	Total           total     `json:"total"`
	Type            string    `json:"type"`
}

// errNoDecimals is the reason most dropped rows are dropped.
var errNoDecimals = errors.New("token has no decimals")

// toTransfer adapts one row. The address argument must already be lowercase.
func (t tokenTransfer) toTransfer(chainLabel, providerName, address string) (core.Transfer, error) {
	if t.Timestamp.IsZero() {
		return core.Transfer{}, errors.New("missing timestamp")
	}

	decimals, err := pickDecimals(t.Token.Decimals, t.Total.Decimals)
	if err != nil {
		return core.Transfer{}, err
	}

	symbol := deref(t.Token.Symbol)
	amount, err := core.ParseAmount(t.Total.Value, decimals, symbol)
	if err != nil {
		return core.Transfer{}, err
	}

	from := strings.ToLower(t.From.Hash)
	to := strings.ToLower(t.To.Hash)

	direction := core.DirectionIn
	counterparty := from
	if from == address {
		direction = core.DirectionOut
		counterparty = to
	}

	return core.Transfer{
		Chain:        chainLabel,
		Provider:     providerName,
		TxHash:       t.TransactionHash,
		Timestamp:    t.Timestamp.UTC(),
		From:         from,
		To:           to,
		Counterparty: counterparty,
		Direction:    direction,
		Token: core.Token{
			Symbol:   symbol,
			Contract: strings.ToLower(t.Token.AddressHash),
			Decimals: decimals,
		},
		Amount:     amount,
		AmountText: amount.String(),
	}, nil
}

// pickDecimals takes the token's value and falls back to the transfer's.
// A null in both is a refusal rather than a default: eighteen is the common
// case, but printing a confident number derived from a guess is worse than
// dropping a row that was almost certainly an airdrop anyway.
func pickDecimals(candidates ...*string) (int32, error) {
	for _, c := range candidates {
		if c == nil || strings.TrimSpace(*c) == "" {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(*c), 10, 32)
		if err != nil {
			return 0, fmt.Errorf("decimals %q: %w", *c, err)
		}
		if n < 0 || n > 36 {
			return 0, fmt.Errorf("decimals %d out of range", n)
		}
		return int32(n), nil
	}
	return 0, errNoDecimals
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
