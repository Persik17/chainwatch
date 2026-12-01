package sanctions

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func golden(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "sdn.csv"))
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	return b
}

func loadGolden(t *testing.T) *List {
	t.Helper()
	l, err := Parse(strings.NewReader(string(golden(t))), "test", time.Now())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return l
}

func TestParseExtractsEveryAddress(t *testing.T) {
	t.Parallel()

	l := loadGolden(t)

	// Two addresses on the first designation, three on the second, one on
	// the fourth. The third carries none and must not add an empty entry.
	if l.Len() != 6 {
		t.Fatalf("Len() = %d, want 6", l.Len())
	}
}

func TestLookupFindsDesignations(t *testing.T) {
	t.Parallel()

	l := loadGolden(t)

	hits := l.Lookup("TNiq9AXBp9EjUqhDhrwrfvAA8U3GUQZH81")
	if len(hits) != 1 {
		t.Fatalf("got %d hits, want 1", len(hits))
	}
	if hits[0].Name != "BANK EXAMPLE" {
		t.Errorf("name = %q", hits[0].Name)
	}
	if hits[0].Network != "TRX" {
		t.Errorf("network = %q, want TRX", hits[0].Network)
	}
	if hits[0].EntityID != "4632" {
		t.Errorf("entity = %q", hits[0].EntityID)
	}
	if len(hits[0].Programs) != 2 || hits[0].Programs[0] != "IRAN" || hits[0].Programs[1] != "SDGT" {
		t.Errorf("programs = %v, want [IRAN SDGT]", hits[0].Programs)
	}
}

func TestLookupIsCaseInsensitiveForEVM(t *testing.T) {
	t.Parallel()

	l := loadGolden(t)

	// Hex has no case, and explorers disagree about checksummed spelling.
	// Missing a designation over letter case is the worst kind of miss.
	for _, probe := range []string{
		"0xAABBCCDDEEFF00112233445566778899AaBbCcDd",
		"0xaabbccddeeff00112233445566778899aabbccdd",
		"0XAABBCCDDEEFF00112233445566778899AABBCCDD",
	} {
		if hits := l.Lookup(probe); len(hits) != 1 {
			t.Errorf("Lookup(%q) got %d hits, want 1", probe, len(hits))
		}
	}
}

func TestLookupIsCaseSensitiveForBase58(t *testing.T) {
	t.Parallel()

	l := loadGolden(t)

	// Base58 case is data. Folding it would merge addresses that are not
	// the same address, and flag people who are not on the list.
	if hits := l.Lookup(strings.ToLower("TNiq9AXBp9EjUqhDhrwrfvAA8U3GUQZH81")); len(hits) != 0 {
		t.Errorf("a lowercased TRON address matched; got %d hits, want 0", len(hits))
	}
}

func TestLookupMisses(t *testing.T) {
	t.Parallel()

	l := loadGolden(t)

	for _, probe := range []string{
		"0x2222222222222222222222222222222222222222",
		"TNXoiAJ3dct8Fjg4M9fkLFh9S2v9TXc32G",
		"",
		"   ",
	} {
		if hits := l.Lookup(probe); len(hits) != 0 {
			t.Errorf("Lookup(%q) matched %d entries, want 0", probe, len(hits))
		}
	}
}

func TestNetworks(t *testing.T) {
	t.Parallel()

	got := loadGolden(t).Networks()

	want := map[string]int{"ETH": 2, "TRX": 1, "XBT": 2, "USDT": 1}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("Networks()[%q] = %d, want %d", k, got[k], v)
		}
	}
}

func TestParseRejectsAListWithNoAddresses(t *testing.T) {
	t.Parallel()

	// A truncated or redesigned file that parses cleanly but yields nothing
	// must be an error, not an empty list that silently clears everyone.
	const noAddresses = `1,"SOMEONE",-0- ,"SDGT",-0- ,-0- ,-0- ,-0- ,-0- ,-0- ,-0- ,"nothing here"`

	if _, err := Parse(strings.NewReader(noAddresses), "test", time.Now()); !errors.Is(err, ErrNoData) {
		t.Errorf("error = %v, want ErrNoData", err)
	}
}

func TestParseSurvivesMalformedRows(t *testing.T) {
	t.Parallel()

	// The real file is not RFC 4180 clean. A broken row in the middle must
	// not cost the rows around it.
	body := `1,"BROKEN
2,"GOOD ENTITY",-0- ,"CYBER2",-0- ,-0- ,-0- ,-0- ,-0- ,-0- ,-0- ,"Digital Currency Address - ETH 0x3333333333333333333333333333333333333333"`

	l, err := Parse(strings.NewReader(body), "test", time.Now())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(l.Lookup("0x3333333333333333333333333333333333333333")) != 1 {
		t.Error("the good row was lost with the broken one")
	}
}

func TestNilListIsUsable(t *testing.T) {
	t.Parallel()

	// Screening is optional, so a nil list reaches the renderer whenever it
	// was skipped or failed.
	var l *List
	if l.Len() != 0 || l.Lookup("0xabc") != nil || len(l.Networks()) != 0 {
		t.Error("a nil list is not safe to call")
	}
}

func TestParsePrograms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want []string
	}{
		{"IRAN] [SDGT] [IRGC", []string{"IRAN", "SDGT", "IRGC"}},
		{"CYBER2", []string{"CYBER2"}},
		{"-0-", nil},
		{"", nil},
		{"  SDGT  ", []string{"SDGT"}},
	}

	for _, tc := range tests {
		got := parsePrograms(tc.in)
		if len(got) != len(tc.want) {
			t.Errorf("parsePrograms(%q) = %v, want %v", tc.in, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("parsePrograms(%q) = %v, want %v", tc.in, got, tc.want)
				break
			}
		}
	}
}

// ---------------------------------------------------------------- loader

func TestLoaderDownloadsAndCaches(t *testing.T) {
	t.Parallel()

	body := golden(t)
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	dir := t.TempDir()
	ld := NewLoader(WithURL(srv.URL), WithCacheDir(dir))

	first, err := ld.Load(context.Background())
	if err != nil {
		t.Fatalf("first Load: %v", err)
	}
	if first.Len() != 6 || first.Stale {
		t.Errorf("first load: len %d, stale %v", first.Len(), first.Stale)
	}

	second, err := ld.Load(context.Background())
	if err != nil {
		t.Fatalf("second Load: %v", err)
	}
	if second.Len() != 6 {
		t.Errorf("second load len = %d", second.Len())
	}
	// Six megabytes per run to re-read a list that changes weekly would be
	// rude to the source and slow for the user.
	if calls != 1 {
		t.Errorf("server was called %d times, want 1", calls)
	}
}

func TestLoaderFallsBackToStaleCache(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ofac-sdn.csv"), golden(t), 0o644); err != nil {
		t.Fatalf("seed cache: %v", err)
	}
	// Age it past any TTL.
	old := time.Now().Add(-30 * 24 * time.Hour)
	_ = os.Chtimes(filepath.Join(dir, "ofac-sdn.csv"), old, old)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	ld := NewLoader(WithURL(srv.URL), WithCacheDir(dir), WithTTL(time.Hour))

	got, err := ld.Load(context.Background())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// Screening against last month's list beats not screening, as long as
	// the report says which one it used.
	if !got.Stale {
		t.Error("a fallback to an old cache was not marked stale")
	}
	if got.Len() != 6 {
		t.Errorf("len = %d, want 6", got.Len())
	}
}

func TestLoaderFailsWithNoCacheAndNoNetwork(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	ld := NewLoader(WithURL(srv.URL), WithCacheDir(t.TempDir()))

	if _, err := ld.Load(context.Background()); err == nil {
		t.Error("Load succeeded with no data anywhere")
	}
}

func TestLoaderDoesNotCacheAnUnparseableDownload(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>maintenance</html>"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	ld := NewLoader(WithURL(srv.URL), WithCacheDir(dir))

	if _, err := ld.Load(context.Background()); err == nil {
		t.Fatal("an HTML page was accepted as a sanctions list")
	}
	// Caching it would poison every run until the TTL expired.
	if _, err := os.Stat(filepath.Join(dir, "ofac-sdn.csv")); err == nil {
		t.Error("an unparseable download was written to the cache")
	}
}

func TestLoaderRespectsContext(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(2 * time.Second)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	ld := NewLoader(WithURL(srv.URL), WithCacheDir(t.TempDir()))

	start := time.Now()
	if _, err := ld.Load(ctx); err == nil {
		t.Error("Load ignored the deadline")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("Load took %v past a 50ms deadline", elapsed)
	}
}
