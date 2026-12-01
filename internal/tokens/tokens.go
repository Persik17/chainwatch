// Package tokens interprets what the user typed after -token.
//
// There is deliberately no catalog of contract addresses here. Shipping a
// hardcoded list means shipping a list that can be wrong, and a wrong address
// produces an empty result that looks like an answer. The split is instead by
// shape: anything that looks like an address is matched exactly, anything
// else is treated as a ticker and matched on the symbol the explorer reports.
package tokens

import "strings"

// Common tickers, used only to fill in the help text. Nothing filters on
// this list, so an omission costs nothing.
var common = []string{"USDT", "USDC", "DAI", "WETH", "WBTC"}

// Resolve splits the -token values into exact contract matches and symbol
// matches.
//
// A contract address is unambiguous and can usually be pushed to the server.
// A ticker cannot: symbols are not unique and nothing stops a worthless
// contract from calling itself USDT, so a ticker is a convenience for
// looking, and a contract address is what to use when the answer has to be
// exact. The report prints the contract alongside the symbol for that reason.
func Resolve(values []string) (contracts, symbols []string) {
	seenC := map[string]struct{}{}
	seenS := map[string]struct{}{}

	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}

		if looksLikeContract(v) {
			k := strings.ToLower(v)
			if _, dup := seenC[k]; !dup {
				seenC[k] = struct{}{}
				contracts = append(contracts, k)
			}
			continue
		}

		k := strings.ToUpper(v)
		if _, dup := seenS[k]; !dup {
			seenS[k] = struct{}{}
			symbols = append(symbols, k)
		}
	}
	return contracts, symbols
}

// Common lists the tickers shown in the help text.
func Common() []string {
	out := make([]string, len(common))
	copy(out, common)
	return out
}

// looksLikeContract is a shape check, not validation: an EVM contract starts
// with 0x, a TRON one is 34 characters starting with T. Anything else is a
// ticker, and a typo in a ticker simply matches nothing.
func looksLikeContract(s string) bool {
	return strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") ||
		(len(s) == 34 && s[0] == 'T')
}
