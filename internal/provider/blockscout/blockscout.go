// Package blockscout implements the provider strategy for EVM networks that
// run a public Blockscout instance.
//
// Blockscout rather than the Etherscan family, for one reason: no credentials.
// Etherscan V2 needs a key for every chain and puts BNB Smart Chain behind a
// paid tier, which makes a tool that reads public ledgers require a signup
// before it shows anyone anything. The public Blockscout instances answer
// anonymous requests, and their v2 API takes filter=from, so "what left this
// wallet" is a question the server answers rather than something filtered on
// the way out.
package blockscout

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/Persik17/chainwatch/internal/core"
	"github.com/Persik17/chainwatch/internal/httpx"
	"github.com/Persik17/chainwatch/internal/provider"
)

// pageSize is fixed by the instance: v2 returns 50 items and paginates with
// an opaque cursor. The limit a caller asks for is therefore applied after
// the fetch, which the client-side filter decorator already does.
const pageSize = 50

// Client is the Blockscout strategy for one chain.
type Client struct {
	chain Chain
	host  string
	http  *httpx.Client
}

// Option configures a Client.
type Option func(*Client)

// WithHost points the client at another instance, which is how the tests aim
// it at an httptest server.
func WithHost(h string) Option {
	return func(c *Client) { c.host = strings.TrimRight(h, "/") }
}

// New builds the strategy for a chain. There is no key to pass.
func New(chain Chain, hc *httpx.Client, opts ...Option) (*Client, error) {
	if hc == nil {
		return nil, errors.New("blockscout: nil http client")
	}
	if chain.Host == "" {
		return nil, fmt.Errorf("blockscout: chain %q has no host", chain.Name)
	}

	c := &Client{chain: chain, host: strings.TrimRight(chain.Host, "/"), http: hc}
	for _, o := range opts {
		o(c)
	}
	return c, nil
}

// Name identifies the strategy.
func (c *Client) Name() string { return "blockscout:" + c.chain.Name }

// Chain is the label shown in the table.
func (c *Client) Chain() string { return c.chain.Label }

// Transfers fetches ERC-20 transfers leaving the address.
func (c *Client) Transfers(ctx context.Context, address string, opt provider.Options) ([]core.Transfer, error) {
	q := url.Values{}
	q.Set("type", "ERC-20")

	// Same idea as TronGrid's only_from: let the instance do the filtering
	// when it can, and omit the parameter when both directions are wanted.
	switch opt.Flow {
	case provider.FlowIn:
		q.Set("filter", "to")
	case provider.FlowAll:
		// no filter parameter
	default:
		q.Set("filter", "from")
	}

	// A single contract can be narrowed server side; several cannot, so the
	// request widens and the filter decorator cuts it down.
	if len(opt.Contracts) == 1 && len(opt.Symbols) == 0 {
		q.Set("token", opt.Contracts[0])
	}

	endpoint := fmt.Sprintf("%s/api/v2/addresses/%s/token-transfers?%s",
		c.host, url.PathEscape(address), q.Encode())

	var raw response
	if err := c.http.GetJSON(ctx, endpoint, nil, &raw); err != nil {
		return nil, fmt.Errorf("%s: %w", c.Name(), err)
	}

	return c.adapt(raw.Items, strings.ToLower(address)), nil
}

// adapt maps the DTOs onto the domain model.
func (c *Client) adapt(items []tokenTransfer, address string) []core.Transfer {
	out := make([]core.Transfer, 0, len(items))

	for _, it := range items {
		t, err := it.toTransfer(c.chain.Label, c.Name(), address)
		if err != nil {
			// Rows are dropped rather than failing the page. On a busy
			// wallet most of these are airdropped tokens with no metadata
			// at all: no symbol, no decimals, nothing to denominate an
			// amount in. Guessing eighteen decimals for those would print
			// confident numbers that mean nothing.
			continue
		}
		out = append(out, t)
	}
	return out
}
