package blockscout

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Persik17/chainwatch/internal/core"
	"github.com/Persik17/chainwatch/internal/httpx"
	"github.com/Persik17/chainwatch/internal/provider"
)

const watched = "0x28c6c06298d514db089934071355e5743bf21d60"

func golden(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "token_transfers.json"))
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	return b
}

func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	hc := httpx.New(httpx.WithRetries(0), httpx.WithBackoff(time.Millisecond))
	c, err := New(Ethereum, hc, WithHost(srv.URL))
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	return c
}

func TestNewRejectsNilClient(t *testing.T) {
	t.Parallel()

	if _, err := New(Ethereum, nil); err == nil {
		t.Error("New accepted a nil http client")
	}
}

func TestNewNeedsNoCredentials(t *testing.T) {
	t.Parallel()

	// The whole reason this package replaced the Etherscan one: a public
	// ledger reader should not require a signup.
	if _, err := New(Ethereum, httpx.New()); err != nil {
		t.Errorf("New returned error without a key: %v", err)
	}
}

func TestTransfersParsesGolden(t *testing.T) {
	t.Parallel()

	body := golden(t)
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	})

	got, err := c.Transfers(context.Background(), watched, provider.Options{})
	if err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}

	// Five rows in, four out: one has null decimals on both the token and
	// the transfer and cannot be denominated at all.
	if len(got) != 4 {
		t.Fatalf("got %d transfers, want 4", len(got))
	}

	first := got[0]
	if first.Direction != core.DirectionOut {
		t.Errorf("direction = %q, want out", first.Direction)
	}
	if first.AmountText != "1500" {
		t.Errorf("amount = %q, want \"1500\"", first.AmountText)
	}
	if first.Counterparty != "0x716aed6dfecbe532a2a8daed40fd72169ba4d009" {
		t.Errorf("counterparty = %q, it should be lowercased", first.Counterparty)
	}
	if first.Chain != "ETH" {
		t.Errorf("chain = %q, want \"ETH\"", first.Chain)
	}
	want := time.Date(2026, 11, 25, 12, 20, 11, 0, time.UTC)
	if !first.Timestamp.Equal(want) {
		t.Errorf("timestamp = %v, want %v", first.Timestamp, want)
	}
}

func TestTransfersKeepsIncomingForTheFilterToDrop(t *testing.T) {
	t.Parallel()

	body := golden(t)
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	})

	got, err := c.Transfers(context.Background(), watched, provider.Options{})
	if err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}

	var incoming int
	for _, tr := range got {
		if tr.Direction == core.DirectionIn {
			incoming++
		}
	}
	// filter=from is asked for, but direction is still decided here so the
	// adapter stays correct if the instance ignores the parameter.
	if incoming != 1 {
		t.Errorf("got %d incoming transfers, want 1 before filtering", incoming)
	}
}

func TestTransfersDropsTokensWithoutDecimals(t *testing.T) {
	t.Parallel()

	body := golden(t)
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	})

	got, err := c.Transfers(context.Background(), watched, provider.Options{})
	if err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}

	for _, tr := range got {
		if tr.Token.Contract == "0x47789ae60ef62587c8bda39547873a660f3fc145" {
			t.Error("a token with null decimals was given an amount anyway")
		}
	}
}

func TestTransfersFallsBackToTransferDecimals(t *testing.T) {
	t.Parallel()

	body := golden(t)
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	})

	got, err := c.Transfers(context.Background(), watched, provider.Options{})
	if err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}

	for _, tr := range got {
		if tr.Token.Symbol != "ODD" {
			continue
		}
		// token.decimals is null here but total.decimals says 4, so the row
		// survives rather than being thrown away with the metadata-less ones.
		if tr.Token.Decimals != 4 {
			t.Errorf("ODD decimals = %d, want 4", tr.Token.Decimals)
		}
		if tr.AmountText != "420" {
			t.Errorf("ODD amount = %q, want \"420\"", tr.AmountText)
		}
		return
	}
	t.Fatal("the ODD transfer was dropped; the decimals fallback did not apply")
}

func TestTransfersHandlesEighteenDecimals(t *testing.T) {
	t.Parallel()

	body := golden(t)
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	})

	got, err := c.Transfers(context.Background(), watched, provider.Options{})
	if err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}

	for _, tr := range got {
		if tr.Token.Symbol == "DAI" {
			if tr.AmountText != "2" {
				t.Errorf("DAI amount = %q, want \"2\"", tr.AmountText)
			}
			return
		}
	}
	t.Fatal("DAI transfer missing from the result")
}

func TestTransfersSendsExpectedRequest(t *testing.T) {
	t.Parallel()

	var gotPath string
	var gotQuery url.Values

	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.Query()
		_, _ = w.Write([]byte(`{"items":[]}`))
	})

	_, err := c.Transfers(context.Background(), watched, provider.Options{
		Contracts: []string{"0xdac17f958d2ee523a2206206994597c13d831ec7"},
	})
	if err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}

	if want := "/api/v2/addresses/" + watched + "/token-transfers"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	if gotQuery.Get("type") != "ERC-20" {
		t.Errorf("type = %q", gotQuery.Get("type"))
	}
	// Direction is the server's problem here, same as only_from on TronGrid.
	if gotQuery.Get("filter") != "from" {
		t.Errorf("filter = %q, want \"from\"", gotQuery.Get("filter"))
	}
	if gotQuery.Get("token") != "0xdac17f958d2ee523a2206206994597c13d831ec7" {
		t.Errorf("token = %q", gotQuery.Get("token"))
	}
}

func TestTransfersOmitsTokenWhenSeveralRequested(t *testing.T) {
	t.Parallel()

	var gotQuery url.Values
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		_, _ = w.Write([]byte(`{"items":[]}`))
	})

	_, err := c.Transfers(context.Background(), watched, provider.Options{
		Contracts: []string{"0xaaa", "0xbbb"},
	})
	if err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}
	if v := gotQuery.Get("token"); v != "" {
		t.Errorf("token = %q, want it omitted so nothing is silently dropped", v)
	}
}

func TestTransfersEmptyIsNotAnError(t *testing.T) {
	t.Parallel()

	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"items":[],"next_page_params":null}`))
	})

	got, err := c.Transfers(context.Background(), watched, provider.Options{})
	if err != nil {
		t.Fatalf("an empty result was reported as an error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("got %d transfers, want 0", len(got))
	}
}

func TestTransfersReportsHTTPFailure(t *testing.T) {
	t.Parallel()

	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"forbidden"}`))
	})

	if _, err := c.Transfers(context.Background(), watched, provider.Options{}); err == nil {
		t.Error("a 403 was accepted as a result")
	}
}

func TestPickDecimals(t *testing.T) {
	t.Parallel()

	s := func(v string) *string { return &v }

	tests := []struct {
		name    string
		in      []*string
		want    int32
		wantErr bool
	}{
		{"token value", []*string{s("6"), s("18")}, 6, false},
		{"falls through a nil", []*string{nil, s("4")}, 4, false},
		{"falls through a blank", []*string{s("  "), s("8")}, 8, false},
		{"zero is valid", []*string{s("0")}, 0, false},
		{"all nil", []*string{nil, nil}, 0, true},
		{"not a number", []*string{s("six")}, 0, true},
		{"negative", []*string{s("-1")}, 0, true},
		{"absurd", []*string{s("99")}, 0, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := pickDecimals(tc.in...)
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestChainLookup(t *testing.T) {
	t.Parallel()

	if c, ok := ByName("OPTIMISM"); !ok || c.Label != "OP" {
		t.Errorf("ByName(\"OPTIMISM\") = %+v, %v", c, ok)
	}
	if _, ok := ByName("solana"); ok {
		t.Error("ByName accepted a non-EVM chain")
	}
	if len(Names()) != len(Known()) {
		t.Error("Names and Known disagree about how many chains exist")
	}

	// Every chain needs a host: there is no shared base URL here, so a blank
	// one would build a strategy that requests a relative path.
	for _, c := range Known() {
		if c.Host == "" {
			t.Errorf("chain %q has no host", c.Name)
		}
		if c.Label == "" {
			t.Errorf("chain %q has no label", c.Name)
		}
	}
}

func TestTransfersSendsDirectionToTheServer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		flow provider.Flow
		want string // empty means the parameter must be absent
	}{
		{"zero value is outgoing", provider.Flow(""), "from"},
		{"out", provider.FlowOut, "from"},
		{"in", provider.FlowIn, "to"},
		{"all omits the filter", provider.FlowAll, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var got url.Values
			c := serve(t, func(w http.ResponseWriter, r *http.Request) {
				got = r.URL.Query()
				_, _ = w.Write([]byte(`{"items":[]}`))
			})

			if _, err := c.Transfers(context.Background(), watched, provider.Options{Flow: tc.flow}); err != nil {
				t.Fatalf("Transfers returned error: %v", err)
			}
			if v := got.Get("filter"); v != tc.want {
				t.Errorf("filter = %q, want %q", v, tc.want)
			}
		})
	}
}
