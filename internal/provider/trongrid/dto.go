package trongrid

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Persik17/chainwatch/internal/core"
)

// response is TronGrid's envelope.
//
// Error is a RawMessage because the field is a plain string on some failures
// and an object on others. Decoding it as a string would turn one kind of
// outage into a json error that reads like a bug here.
type response struct {
	Data    []trc20Tx       `json:"data"`
	Success bool            `json:"success"`
	Error   json.RawMessage `json:"error"`
	Meta    struct {
		At       int64 `json:"at"`
		PageSize int   `json:"page_size"`
	} `json:"meta"`
}

func (r response) errorText() string {
	s := strings.TrimSpace(string(r.Error))
	s = strings.Trim(s, `"`)
	if s == "" || s == "null" {
		return "no detail returned"
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// trc20Tx is one TRC20 event.
//
// Unlike the Etherscan family, the timestamp is a real number and in
// milliseconds, and decimals arrive as a number inside token_info. Amounts
// are still a string, which is correct: a uint256 does not fit in a JSON
// number and any client that treats it as one has already lost precision.
type trc20Tx struct {
	TransactionID  string `json:"transaction_id"`
	BlockTimestamp int64  `json:"block_timestamp"`
	From           string `json:"from"`
	To             string `json:"to"`
	Type           string `json:"type"`
	Value          string `json:"value"`
	TokenInfo      struct {
		Symbol   string `json:"symbol"`
		Address  string `json:"address"`
		Decimals int32  `json:"decimals"`
		Name     string `json:"name"`
	} `json:"token_info"`
}

// toTransfer adapts one event.
func (t trc20Tx) toTransfer(chainLabel, providerName, address string) (core.Transfer, error) {
	if t.BlockTimestamp <= 0 {
		return core.Transfer{}, fmt.Errorf("block_timestamp %d is not a time", t.BlockTimestamp)
	}
	if d := t.TokenInfo.Decimals; d < 0 || d > 36 {
		return core.Transfer{}, fmt.Errorf("decimals %d out of range", d)
	}

	amount, err := core.ParseAmount(t.Value, t.TokenInfo.Decimals, t.TokenInfo.Symbol)
	if err != nil {
		return core.Transfer{}, err
	}

	// TRON addresses are base58 and case sensitive, so unlike the EVM side
	// nothing here is lowercased.
	direction := core.DirectionIn
	counterparty := t.From
	if t.From == address {
		direction = core.DirectionOut
		counterparty = t.To
	}

	return core.Transfer{
		Chain:        chainLabel,
		Provider:     providerName,
		TxHash:       t.TransactionID,
		Timestamp:    time.UnixMilli(t.BlockTimestamp).UTC(),
		From:         t.From,
		To:           t.To,
		Counterparty: counterparty,
		Direction:    direction,
		Token: core.Token{
			Symbol:   t.TokenInfo.Symbol,
			Contract: t.TokenInfo.Address,
			Decimals: t.TokenInfo.Decimals,
		},
		Amount:     amount,
		AmountText: amount.String(),
	}, nil
}
