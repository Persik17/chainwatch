// Package provider defines the one thing every explorer has in common and
// nothing it does not.
//
// Each chain is a separate strategy. Tronscan, TronGrid and the Etherscan
// family disagree about almost everything that matters: base URL, how the
// address is passed, whether outgoing transfers can be filtered server side,
// how a timestamp is encoded, where the token decimals live, and what an
// empty result looks like. Hiding that behind one interface is the point:
// metrics and rendering never learn which chain a transfer came from, beyond
// the label printed in a column.
//
// Implementations live in subpackages and depend on this one. Wiring them
// together lives in internal/registry, which depends on both, so that this
// package stays free of any knowledge of who implements it.
package provider

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Persik17/chainwatch/internal/core"
)

// Sentinel errors a builder or a strategy may report.
var (
	// ErrNotConfigured means the strategy is known but cannot run, usually
	// for a missing API key. The registry turns this into a skip with a
	// reason rather than a failure.
	ErrNotConfigured = errors.New("provider: not configured")

	// ErrUnsupported means this strategy cannot serve that address family.
	ErrUnsupported = errors.New("provider: address family not supported")
)

// Flow is which side of the address to look at.
//
// It exists because "where did this wallet send money" and "who funded it"
// are the same query with one parameter flipped, and because a wallet that
// only receives looks broken under an outflow-only tool: the honest answer
// there is not an empty table, it is the other direction.
type Flow string

// Directions a query can take. The zero value means FlowOut, so a caller
// that does not care keeps the original behaviour.
const (
	FlowOut Flow = "out"
	FlowIn  Flow = "in"
	FlowAll Flow = "all"
)

// ParseFlow reads a flow from user input, defaulting to outgoing.
func ParseFlow(s string) (Flow, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "out", "outgoing", "from":
		return FlowOut, true
	case "in", "incoming", "to":
		return FlowIn, true
	case "all", "both":
		return FlowAll, true
	default:
		return FlowOut, false
	}
}

// Label describes the flow in the words the report prints.
func (f Flow) Label() string {
	switch f {
	case FlowIn:
		return "incoming"
	case FlowAll:
		return "all"
	default:
		return "outgoing"
	}
}

// Options narrow what a strategy should fetch.
//
// A strategy applies whatever part of this it can server side and ignores the
// rest; WithClientSideFilter then enforces the whole set, so every provider
// ends up honouring the same options regardless of what its API supports.
type Options struct {
	// Flow selects the direction. The zero value is outgoing.
	Flow Flow

	// Limit caps how many transfers to return. Zero means the strategy's
	// own default.
	Limit int

	// Since drops anything older. The zero time means no lower bound.
	Since time.Time

	// Contracts restricts the result to these token contracts. Empty means
	// every token. Values are compared case insensitively.
	Contracts []string

	// Symbols restricts the result to these tickers, for when the user
	// typed USDT rather than an address. Matching is OR with Contracts:
	// either kind of match keeps the transfer.
	//
	// A symbol is not unique and nothing stops a worthless contract from
	// calling itself USDT, so this is the convenient filter and Contracts
	// is the exact one.
	Symbols []string
}

// Provider is the strategy interface: one implementation per explorer.
type Provider interface {
	// Name identifies the strategy in output and in errors.
	Name() string

	// Chain is the network label shown in the table.
	Chain() string

	// Transfers returns the address's transfers in the requested
	// direction, newest first.
	Transfers(ctx context.Context, address string, opt Options) ([]core.Transfer, error)
}

// Filter applies Options to an already fetched slice.
//
// Exported because it is the shared definition of what the options mean.
// A strategy that filters server side and one that does not must agree, and
// the only way to guarantee that is to have one implementation of the rule.
func Filter(in []core.Transfer, opt Options) []core.Transfer {
	contracts := make(map[string]struct{}, len(opt.Contracts))
	for _, c := range opt.Contracts {
		if c = strings.TrimSpace(c); c != "" {
			contracts[strings.ToLower(c)] = struct{}{}
		}
	}
	symbols := make(map[string]struct{}, len(opt.Symbols))
	for _, sym := range opt.Symbols {
		if sym = strings.TrimSpace(sym); sym != "" {
			symbols[strings.ToUpper(sym)] = struct{}{}
		}
	}
	// Counted after trimming: a blank -token value must mean no filter,
	// not a filter that matches nothing.
	filtering := len(contracts) > 0 || len(symbols) > 0

	out := make([]core.Transfer, 0, len(in))
	for _, t := range in {
		if !opt.Flow.keeps(t.Direction) {
			continue
		}
		if !opt.Since.IsZero() && t.Timestamp.Before(opt.Since) {
			continue
		}
		if filtering && !matchesToken(t, contracts, symbols) {
			continue
		}
		out = append(out, t)
	}

	core.SortByTimeDesc(out)

	if opt.Limit > 0 && len(out) > opt.Limit {
		out = out[:opt.Limit]
	}
	return out
}

// matchesToken is the OR: an exact contract hit or a symbol hit keeps it.
func matchesToken(t core.Transfer, contracts, symbols map[string]struct{}) bool {
	if _, ok := contracts[strings.ToLower(t.Token.Contract)]; ok {
		return true
	}
	_, ok := symbols[strings.ToUpper(t.Token.Symbol)]
	return ok
}

// keeps reports whether a transfer in this direction belongs in the result.
func (f Flow) keeps(d core.Direction) bool {
	switch f {
	case FlowIn:
		return d == core.DirectionIn
	case FlowAll:
		return true
	default:
		return d == core.DirectionOut
	}
}
