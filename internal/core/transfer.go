// Package core holds the domain model every provider normalizes into. An
// explorer's JSON shape stops at the edge of its own package; everything
// downstream, metrics and rendering alike, only ever sees these types.
package core

import (
	"sort"
	"strings"
	"time"
)

// Direction says which way value moved relative to the watched address.
type Direction string

// Directions a transfer can have.
const (
	DirectionOut Direction = "out"
	DirectionIn  Direction = "in"
)

// Token identifies the asset that moved.
type Token struct {
	Symbol   string `json:"symbol"`
	Contract string `json:"contract"`
	Decimals int32  `json:"decimals"`
}

// Key identifies a token across chains. Symbols collide, contracts do not.
func (t Token) Key() string {
	if t.Contract != "" {
		return strings.ToLower(t.Contract)
	}
	return strings.ToUpper(t.Symbol)
}

// Label is what a human wants to read in a table.
func (t Token) Label() string {
	if t.Symbol != "" {
		return t.Symbol
	}
	if len(t.Contract) > 10 {
		return t.Contract[:10]
	}
	return t.Contract
}

// Transfer is one token movement, normalized across chains.
type Transfer struct {
	Chain        string    `json:"chain"`
	Provider     string    `json:"provider"`
	TxHash       string    `json:"tx_hash"`
	Timestamp    time.Time `json:"timestamp"`
	From         string    `json:"from"`
	To           string    `json:"to"`
	Counterparty string    `json:"counterparty"`
	Direction    Direction `json:"direction"`
	Token        Token     `json:"token"`
	Amount       Amount    `json:"-"`
	AmountText   string    `json:"amount"`
}

// SortByTimeDesc orders transfers newest first, breaking ties on hash so the
// output of two identical runs is identical. Explorers do not promise a
// stable order within one second, and an unstable table is a table nobody
// trusts.
func SortByTimeDesc(ts []Transfer) {
	sort.SliceStable(ts, func(i, j int) bool {
		if !ts[i].Timestamp.Equal(ts[j].Timestamp) {
			return ts[i].Timestamp.After(ts[j].Timestamp)
		}
		return ts[i].TxHash > ts[j].TxHash
	})
}

// ShortHash trims a transaction hash to something a terminal column can hold.
func ShortHash(h string) string {
	h = strings.TrimPrefix(h, "0x")
	if len(h) <= 12 {
		return h
	}
	return h[:6] + "…" + h[len(h)-4:]
}

// ShortAddr trims an address the same way.
func ShortAddr(a string) string {
	if len(a) <= 14 {
		return a
	}
	return a[:7] + "…" + a[len(a)-5:]
}
