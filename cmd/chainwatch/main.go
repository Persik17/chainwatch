// Command chainwatch shows where the money went out of a wallet.
//
// Give it a TRON or EVM address and it pulls the recent outgoing token
// transfers from the public explorers, merges them, and prints the few
// numbers that say something: which tokens moved, where they went, how
// concentrated the destinations are, and whether the pattern looks manual.
//
// For a window instead of a terminal, see cmd/chainwatch-app. Both call
// internal/app, so they cannot disagree about what a report is.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Persik17/chainwatch/internal/app"
	"github.com/Persik17/chainwatch/internal/provider"
	"github.com/Persik17/chainwatch/internal/provider/blockscout"
	"github.com/Persik17/chainwatch/internal/registry"
	"github.com/Persik17/chainwatch/internal/render"
	"github.com/Persik17/chainwatch/internal/tokens"
)

// version is stamped in at build time with -ldflags.
var version = "dev"

// Exit codes. Partial gets its own code so a script can tell "nothing left
// this wallet" apart from "one explorer was down and I do not know".
const (
	exitOK      = 0
	exitError   = 1
	exitPartial = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

type config struct {
	address  string
	limit    int
	days     int
	top      int
	tokenArg string
	chainArg string
	flowArg  string
	timeout  time.Duration
	rps      int
	noScreen bool
	asJSON   bool
	noStyle  bool
	verbose  bool
	showVer  bool
}

func run(args []string, stdout, stderr io.Writer) int {
	cfg, err := parseFlags(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		fmt.Fprintln(stderr, "error:", err)
		return exitError
	}
	if cfg.showVer {
		fmt.Fprintln(stdout, "chainwatch", version)
		return exitOK
	}

	if cfg.address == "" {
		fmt.Fprintln(stderr, "error: no address given; pass one as the first argument")
		return exitError
	}

	// Ctrl-C has to reach the in-flight HTTP requests, not just stop the
	// print at the end.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var logger provider.Logger
	if cfg.verbose {
		logger = log.New(stderr, "", log.LstdFlags)
	}

	res, err := app.Run(ctx, app.Request{
		Address:       cfg.address,
		Flow:          cfg.flowArg,
		Chains:        splitList(cfg.chainArg),
		Tokens:        splitList(cfg.tokenArg),
		Days:          cfg.days,
		Limit:         cfg.limit,
		TopN:          cfg.top,
		Timeout:       cfg.timeout,
		RPS:           cfg.rps,
		TronKey:       os.Getenv("TRON_PRO_API_KEY"),
		SkipScreening: cfg.noScreen,
		Logger:        logger,
	})
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		if errors.Is(err, registry.ErrNoProviders) {
			fmt.Fprintln(stderr, "hint: known EVM chains are "+strings.Join(blockscout.Names(), ", "))
		}
		return exitError
	}

	if cfg.asJSON {
		if err := writeJSON(stdout, res); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return exitError
		}
	} else {
		style := render.NewStyle(!cfg.noStyle && render.DetectTTY(os.Stdout))
		render.Skips(stdout, toRenderSkips(res.Skipped), style)
		render.Report(stdout, render.Input{
			Report:    res.Report,
			Transfers: res.Transfers,
			Failures:  res.Failures,
			Screening: toRenderScreening(res.Screening),
		}, style)
		render.Hints(stdout, emptyHints(cfg, res), style)
	}

	if res.Partial() {
		return exitPartial
	}
	return exitOK
}

func parseFlags(args []string, stderr io.Writer) (config, error) {
	var cfg config

	fs := flag.NewFlagSet("chainwatch", flag.ContinueOnError)
	fs.SetOutput(stderr)

	fs.IntVar(&cfg.limit, "limit", app.DefaultLimit, "maximum transfers to fetch per chain")
	fs.IntVar(&cfg.days, "days", 0, "only transfers from the last N days (0 means no limit)")
	fs.IntVar(&cfg.top, "top", 0, "how many destinations to list")
	fs.StringVar(&cfg.flowArg, "direction", "out", "which side to look at: out, in or all")
	fs.StringVar(&cfg.tokenArg, "token", "", "comma separated tickers or contracts, for example USDT or 0xdac1…")
	fs.StringVar(&cfg.chainArg, "chains", "", "comma separated EVM chains: "+strings.Join(blockscout.Names(), ", "))
	fs.DurationVar(&cfg.timeout, "timeout", app.DefaultTimeout, "per provider timeout")
	fs.IntVar(&cfg.rps, "rps", app.DefaultRPS, "requests per second per provider")
	fs.BoolVar(&cfg.noScreen, "no-screen", false, "skip the OFAC sanctions check")
	fs.BoolVar(&cfg.asJSON, "json", false, "print the report as JSON")
	fs.BoolVar(&cfg.noStyle, "no-style", false, "never emit terminal escape codes")
	fs.BoolVar(&cfg.verbose, "v", false, "log each provider call to stderr")
	fs.BoolVar(&cfg.showVer, "version", false, "print the version and exit")

	fs.Usage = func() {
		fmt.Fprintf(stderr, "chainwatch %s\n\n", version)
		fmt.Fprintln(stderr, "  Shows the recent outgoing token transfers of a wallet and what they add up to.")
		fmt.Fprintln(stderr, "\nUsage:")
		fmt.Fprintln(stderr, "  chainwatch [flags] <address>")
		fmt.Fprintln(stderr, "\nFlags:")
		fs.PrintDefaults()
		fmt.Fprintln(stderr, "\nNo API key is needed: every source this reads is a public endpoint.")
		fmt.Fprintln(stderr, "\nEnvironment:")
		fmt.Fprintln(stderr, "  TRON_PRO_API_KEY    optional, only raises the TronGrid rate limit")
		fmt.Fprintln(stderr, "\nThe -token flag takes a contract address for an exact match, or a ticker")
		fmt.Fprintln(stderr, "such as "+strings.Join(tokens.Common(), ", ")+" to match on the symbol.")
		fmt.Fprintln(stderr, "\nFor a window instead of a terminal, run chainwatch-app.")
		fmt.Fprintln(stderr, "\nExit codes:")
		fmt.Fprintln(stderr, "  0 complete   1 error   2 partial, at least one source did not answer")
	}

	if err := fs.Parse(args); err != nil {
		return cfg, err
	}

	cfg.address = strings.TrimSpace(fs.Arg(0))
	return cfg, nil
}

// jsonOutput wraps the response with the version that produced it, so a
// stored report says which build it came from.
type jsonOutput struct {
	Version string `json:"version"`
	app.Response
}

func writeJSON(w io.Writer, res app.Response) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(jsonOutput{Version: version, Response: res})
}

func toRenderScreening(in app.Screening) render.Screening {
	out := render.Screening{
		Available: in.Available,
		Source:    in.Source,
		Retrieved: in.Retrieved,
		Stale:     in.Stale,
		Entries:   in.Entries,
		Checked:   in.Checked,
		Error:     in.Error,
		Subject:   make([]render.Hit, 0, len(in.Subject)),
		Hits:      make([]render.Hit, 0, len(in.Hits)),
	}
	for _, h := range in.Subject {
		out.Subject = append(out.Subject, render.Hit{
			Address:   h.Address,
			Chain:     h.Chain,
			Network:   h.Network,
			Name:      h.Name,
			Programs:  h.Programs,
			Transfers: h.Transfers,
			Total:     h.Total,
		})
	}
	for _, h := range in.Hits {
		out.Hits = append(out.Hits, render.Hit{
			Address:   h.Address,
			Chain:     h.Chain,
			Network:   h.Network,
			Name:      h.Name,
			Programs:  h.Programs,
			Transfers: h.Transfers,
			Total:     h.Total,
		})
	}
	return out
}

func toRenderSkips(in []app.Skip) []render.Skip {
	out := make([]render.Skip, 0, len(in))
	for _, s := range in {
		out = append(out, render.Skip{Provider: s.Provider, Reason: s.Reason})
	}
	return out
}

// emptyHints explains an empty result instead of leaving the reader to guess.
//
// Each source returns one page of its most recent transfers, so a token
// filter can legitimately match nothing on a busy wallet: the page was full
// of something else. A bare "no transfers" there reads like the wallet is
// idle, which is the wrong conclusion.
func emptyHints(cfg config, res app.Response) []string {
	if res.Report.Transfers > 0 {
		return nil
	}

	var out []string
	if strings.TrimSpace(cfg.tokenArg) != "" {
		out = append(out,
			"Only the most recent page per chain is fetched, so a token filter can",
			"match nothing while the wallet is active. Try it without -token first.")
	}
	if cfg.days > 0 {
		out = append(out, fmt.Sprintf("The -days %d window may also be narrower than the activity.", cfg.days))
	}
	if len(res.Failures) == 0 && len(out) == 0 && res.Report.Flow == "outgoing" {
		out = append(out, "If this address only receives, try -direction in.")
	}
	return out
}

func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
