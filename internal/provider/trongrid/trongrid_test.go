package trongrid

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Persik17/chainwatch/internal/core"
	"github.com/Persik17/chainwatch/internal/httpx"
	"github.com/Persik17/chainwatch/internal/provider"
)

const watched = "TNPeeaaFB7K9cmo4uQpcSSTvxSLwGUyvRK"

func golden(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "trc20.json"))
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	return b
}

func serve(t *testing.T, h http.HandlerFunc, opts ...Option) *Client {
	t.Helper()

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	hc := httpx.New(httpx.WithRetries(0), httpx.WithBackoff(time.Millisecond))
	c, err := New(hc, append([]Option{WithBaseURL(srv.URL)}, opts...)...)
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	return c
}

func TestNewRejectsNilClient(t *testing.T) {
	t.Parallel()

	if _, err := New(nil); err == nil {
		t.Error("New accepted a nil http client")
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

	// Four events in, two transfers out: an Approval is not a movement of
	// value, and the row with a zero timestamp is unparseable.
	if len(got) != 2 {
		t.Fatalf("got %d transfers, want 2: %+v", len(got), got)
	}

	first := got[0]
	if first.Direction != core.DirectionOut {
		t.Errorf("direction = %q, want out", first.Direction)
	}
	if first.AmountText != "25000" {
		t.Errorf("amount = %q, want \"25000\"", first.AmountText)
	}
	if first.Counterparty != "TJRabPrwbZy45sbavfcjinPJC18kjpRTv8" {
		t.Errorf("counterparty = %q", first.Counterparty)
	}
	if first.Chain != "TRON" {
		t.Errorf("chain = %q, want \"TRON\"", first.Chain)
	}
	// Milliseconds, not seconds: getting this wrong puts transfers in 57470.
	if want := time.UnixMilli(1764500000000).UTC(); !first.Timestamp.Equal(want) {
		t.Errorf("timestamp = %v, want %v", first.Timestamp, want)
	}
}

func TestTransfersPreservesTronAddressCase(t *testing.T) {
	t.Parallel()

	body := golden(t)
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	})

	got, err := c.Transfers(context.Background(), watched, provider.Options{})
	if err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}

	// Base58 is case sensitive. Lowercasing a TRON address, the way the EVM
	// side does, would corrupt it.
	if got[0].From != watched {
		t.Errorf("from = %q, want %q", got[0].From, watched)
	}
}

func TestTransfersSendsServerSideFilters(t *testing.T) {
	t.Parallel()

	var gotPath string
	var gotQuery url.Values
	var gotKey string

	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.Query()
		gotKey = r.Header.Get("TRON-PRO-API-KEY")
		_, _ = w.Write([]byte(`{"data":[],"success":true}`))
	}, WithAPIKey("tron-key"))

	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	_, err := c.Transfers(context.Background(), watched, provider.Options{
		Limit:     50,
		Since:     since,
		Contracts: []string{"TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"},
	})
	if err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}

	if want := "/v1/accounts/" + watched + "/transactions/trc20"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	// This is the whole reason TronGrid was chosen over the Tronscan list
	// API: direction and time range are the server's problem.
	if gotQuery.Get("only_from") != "true" {
		t.Error("only_from was not sent")
	}
	if got, want := gotQuery.Get("min_timestamp"), strconv.FormatInt(since.UnixMilli(), 10); got != want {
		t.Errorf("min_timestamp = %q, want %q", got, want)
	}
	if gotQuery.Get("limit") != "50" {
		t.Errorf("limit = %q, want \"50\"", gotQuery.Get("limit"))
	}
	if gotQuery.Get("contract_address") != "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t" {
		t.Errorf("contract_address = %q", gotQuery.Get("contract_address"))
	}
	if gotKey != "tron-key" {
		t.Errorf("TRON-PRO-API-KEY = %q, want \"tron-key\"", gotKey)
	}
}

func TestTransfersWorksWithoutAPIKey(t *testing.T) {
	t.Parallel()

	var sawHeader bool
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		_, sawHeader = r.Header["Tron-Pro-Api-Key"]
		_, _ = w.Write([]byte(`{"data":[],"success":true}`))
	})

	if _, err := c.Transfers(context.Background(), watched, provider.Options{}); err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}
	// The key is optional on TronGrid; sending an empty one is worse than
	// sending none.
	if sawHeader {
		t.Error("an empty TRON-PRO-API-KEY header was sent")
	}
}

func TestTransfersClampsLimitToPageSize(t *testing.T) {
	t.Parallel()

	var got string
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query().Get("limit")
		_, _ = w.Write([]byte(`{"data":[],"success":true}`))
	})

	if _, err := c.Transfers(context.Background(), watched, provider.Options{Limit: 5000}); err != nil {
		t.Fatalf("Transfers returned error: %v", err)
	}
	if got != "200" {
		t.Errorf("limit = %q, want it clamped to \"200\"", got)
	}
}

func TestTransfersReportsAPIFailure(t *testing.T) {
	t.Parallel()

	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":false,"error":"invalid address"}`))
	})

	_, err := c.Transfers(context.Background(), watched, provider.Options{})
	if !errors.Is(err, ErrAPI) {
		t.Fatalf("error = %v, want ErrAPI", err)
	}
	if !strings.Contains(err.Error(), "invalid address") {
		t.Errorf("error lost the detail: %v", err)
	}
}

func TestTransfersHandlesObjectShapedError(t *testing.T) {
	t.Parallel()

	// TronGrid returns error as a string sometimes and as an object other
	// times. Both must come out as a readable failure, not a decode panic.
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":false,"error":{"code":"RATE_LIMIT","message":"slow down"}}`))
	})

	err := func() error {
		_, err := c.Transfers(context.Background(), watched, provider.Options{})
		return err
	}()
	if !errors.Is(err, ErrAPI) {
		t.Fatalf("error = %v, want ErrAPI", err)
	}
	if !strings.Contains(err.Error(), "RATE_LIMIT") {
		t.Errorf("error lost the detail: %v", err)
	}
}

func TestTransfersEmptyResultIsNotAnError(t *testing.T) {
	t.Parallel()

	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[],"success":true,"meta":{"page_size":0}}`))
	})

	got, err := c.Transfers(context.Background(), watched, provider.Options{})
	if err != nil {
		t.Fatalf("an empty result was reported as an error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("got %d transfers, want 0", len(got))
	}
}

func TestTransfersSendsDirectionToTheServer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		flow     provider.Flow
		onlyFrom string
		onlyTo   string
	}{
		{"zero value is outgoing", provider.Flow(""), "true", ""},
		{"out", provider.FlowOut, "true", ""},
		{"in", provider.FlowIn, "", "true"},
		{"all omits both", provider.FlowAll, "", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var got url.Values
			c := serve(t, func(w http.ResponseWriter, r *http.Request) {
				got = r.URL.Query()
				_, _ = w.Write([]byte(`{"data":[],"success":true}`))
			})

			if _, err := c.Transfers(context.Background(), watched, provider.Options{Flow: tc.flow}); err != nil {
				t.Fatalf("Transfers returned error: %v", err)
			}
			if v := got.Get("only_from"); v != tc.onlyFrom {
				t.Errorf("only_from = %q, want %q", v, tc.onlyFrom)
			}
			if v := got.Get("only_to"); v != tc.onlyTo {
				t.Errorf("only_to = %q, want %q", v, tc.onlyTo)
			}
		})
	}
}
