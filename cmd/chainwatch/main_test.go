package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/Persik17/chainwatch/internal/app"
)

func TestParseFlagsDefaults(t *testing.T) {
	t.Parallel()

	cfg, err := parseFlags([]string{"TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"}, io.Discard)
	if err != nil {
		t.Fatalf("parseFlags returned error: %v", err)
	}

	if cfg.address != "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t" {
		t.Errorf("address = %q", cfg.address)
	}
	if cfg.limit != app.DefaultLimit {
		t.Errorf("limit = %d, want %d", cfg.limit, app.DefaultLimit)
	}
	if cfg.timeout != app.DefaultTimeout {
		t.Errorf("timeout = %v, want %v", cfg.timeout, app.DefaultTimeout)
	}
	if cfg.asJSON || cfg.noStyle || cfg.verbose {
		t.Error("a boolean flag defaulted to true")
	}
}

func TestParseFlagsReadsAddressAfterFlags(t *testing.T) {
	t.Parallel()

	cfg, err := parseFlags([]string{"-limit", "5", "-json", "0xdac17f958d2ee523a2206206994597c13d831ec7"}, io.Discard)
	if err != nil {
		t.Fatalf("parseFlags returned error: %v", err)
	}
	if cfg.limit != 5 || !cfg.asJSON {
		t.Errorf("flags not applied: %+v", cfg)
	}
	if cfg.address != "0xdac17f958d2ee523a2206206994597c13d831ec7" {
		t.Errorf("address = %q", cfg.address)
	}
}

func TestParseFlagsRejectsUnknown(t *testing.T) {
	t.Parallel()

	if _, err := parseFlags([]string{"-nope"}, io.Discard); err == nil {
		t.Error("an unknown flag was accepted")
	}
}

func TestRunWithoutAddress(t *testing.T) {
	t.Parallel()

	var out, errBuf bytes.Buffer
	if code := run(nil, &out, &errBuf); code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(errBuf.String(), "no address given") {
		t.Errorf("stderr = %q", errBuf.String())
	}
}

func TestRunRejectsBadAddress(t *testing.T) {
	t.Parallel()

	var out, errBuf bytes.Buffer
	if code := run([]string{"not-an-address"}, &out, &errBuf); code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(errBuf.String(), "unrecognized address") {
		t.Errorf("stderr = %q", errBuf.String())
	}
	// Nothing should have been printed to stdout: a caller piping into jq
	// must not receive half a report.
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want empty", out.String())
	}
}

func TestRunVersion(t *testing.T) {
	t.Parallel()

	var out, errBuf bytes.Buffer
	if code := run([]string{"-version"}, &out, &errBuf); code != exitOK {
		t.Errorf("exit code = %d, want %d", code, exitOK)
	}
	if !strings.Contains(out.String(), "chainwatch") {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestRunUnknownChainExplainsItself(t *testing.T) {
	t.Parallel()

	var out, errBuf bytes.Buffer
	code := run([]string{"-chains", "solana", "0xdac17f958d2ee523a2206206994597c13d831ec7"}, &out, &errBuf)

	if code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	// An error that only says "no provider" sends the reader to the source.
	// Listing what does exist is the difference between a tool and a puzzle.
	if !strings.Contains(errBuf.String(), "ethereum") {
		t.Errorf("stderr did not list the known chains: %q", errBuf.String())
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want empty", out.String())
	}
}

func TestSplitList(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"   ", nil},
		{"USDT", []string{"USDT"}},
		{"USDT,USDC", []string{"USDT", "USDC"}},
		{" USDT , USDC ", []string{"USDT", "USDC"}},
		{"USDT,,USDC", []string{"USDT", "USDC"}},
		{",", nil},
	}

	for _, tc := range tests {
		got := splitList(tc.in)
		if len(got) != len(tc.want) {
			t.Errorf("splitList(%q) = %v, want %v", tc.in, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("splitList(%q) = %v, want %v", tc.in, got, tc.want)
				break
			}
		}
	}
}
