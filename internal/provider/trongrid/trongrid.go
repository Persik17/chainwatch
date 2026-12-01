// Package trongrid implements the provider strategy for TRON.
//
// TronGrid is used rather than the Tronscan list API for one reason that
// matters here: it takes only_from, so "what left this wallet" is a question
// the server answers. Tronscan returns both directions and caps pagination at
// ten thousand rows, which turns the same question into a client-side scan.
package trongrid

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/Persik17/chainwatch/internal/core"
	"github.com/Persik17/chainwatch/internal/httpx"
	"github.com/Persik17/chainwatch/internal/provider"
)

// DefaultBaseURL is the public TronGrid endpoint.
const DefaultBaseURL = "https://api.trongrid.io"

const (
	defaultLimit = 100
	// maxLimit is TronGrid's own ceiling for page_size on this endpoint.
	maxLimit = 200
	chain    = "TRON"
)

// Client is the TRON strategy.
//
// The API key is optional here, which is the difference from the Etherscan
// family: TronGrid answers anonymous requests at a lower rate limit. The key
// raises the limit, so it is used when present and never required.
type Client struct {
	apiKey  string
	baseURL string
	http    *httpx.Client
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL points the client at another host, which is how the tests aim
// it at an httptest server.
func WithBaseURL(u string) Option {
	return func(c *Client) { c.baseURL = strings.TrimRight(u, "/") }
}

// WithAPIKey supplies a TRON-PRO-API-KEY for the higher rate limit.
func WithAPIKey(k string) Option {
	return func(c *Client) { c.apiKey = strings.TrimSpace(k) }
}

// New builds the strategy.
func New(hc *httpx.Client, opts ...Option) (*Client, error) {
	if hc == nil {
		return nil, errors.New("trongrid: nil http client")
	}

	c := &Client{baseURL: DefaultBaseURL, http: hc}
	for _, o := range opts {
		o(c)
	}
	return c, nil
}

// Name identifies the strategy.
func (c *Client) Name() string { return "trongrid" }

// Chain is the label shown in the table.
func (c *Client) Chain() string { return chain }

// Transfers fetches TRC20 transfers leaving the address.
func (c *Client) Transfers(ctx context.Context, address string, opt provider.Options) ([]core.Transfer, error) {
	limit := opt.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}

	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))

	// Direction is the server's problem when it can be: only_from and
	// only_to are exactly the filter, and FlowAll simply omits both.
	switch opt.Flow {
	case provider.FlowIn:
		q.Set("only_to", "true")
	case provider.FlowAll:
		// no direction parameter
	default:
		q.Set("only_from", "true")
	}

	if !opt.Since.IsZero() {
		q.Set("min_timestamp", strconv.FormatInt(opt.Since.UnixMilli(), 10))
	}
	// Like tokentx, this endpoint takes a single contract.
	if len(opt.Contracts) == 1 && len(opt.Symbols) == 0 {
		q.Set("contract_address", opt.Contracts[0])
	}

	endpoint := fmt.Sprintf("%s/v1/accounts/%s/transactions/trc20?%s",
		c.baseURL, url.PathEscape(address), q.Encode())

	var headers map[string]string
	if c.apiKey != "" {
		headers = map[string]string{"TRON-PRO-API-KEY": c.apiKey}
	}

	var raw response
	if err := c.http.GetJSON(ctx, endpoint, headers, &raw); err != nil {
		return nil, fmt.Errorf("%s: %w", c.Name(), err)
	}
	if !raw.Success {
		return nil, fmt.Errorf("%s: %w: %s", c.Name(), ErrAPI, raw.errorText())
	}

	return c.adapt(raw.Data, address), nil
}

// adapt maps the DTOs onto the domain model.
func (c *Client) adapt(items []trc20Tx, address string) []core.Transfer {
	out := make([]core.Transfer, 0, len(items))

	for _, it := range items {
		// The endpoint also reports approvals and other TRC20 events.
		// Only a Transfer moved value.
		if it.Type != "" && !strings.EqualFold(it.Type, "Transfer") {
			continue
		}
		t, err := it.toTransfer(chain, c.Name(), address)
		if err != nil {
			// One unparseable row should not lose the rest of the page.
			continue
		}
		out = append(out, t)
	}
	return out
}

// ErrAPI is what TronGrid reported when it refused to answer.
var ErrAPI = errors.New("trongrid: api error")
