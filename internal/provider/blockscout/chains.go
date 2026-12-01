package blockscout

import "strings"

// Chain is one EVM network with a public Blockscout instance.
//
// Unlike the Etherscan family, there is no single host and no chain id
// parameter: every network runs its own explorer, and some of them sit on a
// vanity domain rather than under blockscout.com. The host is therefore part
// of the chain definition, which is also what keeps this strategy a single
// implementation instead of one per network.
type Chain struct {
	Name  string
	Label string
	Host  string
}

// Chains with a public instance that answers without any credentials.
//
// Verified by request, with this tool's own User-Agent rather than a
// browser's, which turned out to matter: Linea's instance returns a JSON
// response to a browser and an HTML challenge page to anything else, so it
// is not on this list. Several other networks advertise an instance that
// then refuses anonymous traffic outright.
var (
	Ethereum = Chain{Name: "ethereum", Label: "ETH", Host: "https://eth.blockscout.com"}
	Optimism = Chain{Name: "optimism", Label: "OP", Host: "https://explorer.optimism.io"}
	Scroll   = Chain{Name: "scroll", Label: "SCRL", Host: "https://blockscout.scroll.io"}
	Celo     = Chain{Name: "celo", Label: "CELO", Host: "https://explorer.celo.org"}
	Lisk     = Chain{Name: "lisk", Label: "LSK", Host: "https://blockscout.lisk.com"}
)

var known = []Chain{Ethereum, Optimism, Scroll, Celo, Lisk}

// Known returns every chain this package can talk to.
func Known() []Chain {
	out := make([]Chain, len(known))
	copy(out, known)
	return out
}

// ByName looks a chain up by its short name.
func ByName(name string) (Chain, bool) {
	for _, c := range known {
		if strings.EqualFold(c.Name, name) {
			return c, true
		}
	}
	return Chain{}, false
}

// Names lists the chain names, for help text and flag validation.
func Names() []string {
	out := make([]string, 0, len(known))
	for _, c := range known {
		out = append(out, c.Name)
	}
	return out
}
