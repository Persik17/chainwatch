# chainwatch

[![ci](https://github.com/Persik17/chainwatch/actions/workflows/ci.yml/badge.svg)](https://github.com/Persik17/chainwatch/actions/workflows/ci.yml)
[![go report](https://goreportcard.com/badge/github.com/Persik17/chainwatch)](https://goreportcard.com/report/github.com/Persik17/chainwatch)
[![license](https://img.shields.io/badge/license-MIT-black.svg)](LICENSE)

Give it a wallet address, get back where the money went.

`chainwatch` pulls the recent outgoing token transfers for a TRON or EVM
address from the public explorers, merges them into one timeline, and prints
the handful of numbers that actually say something: which tokens moved, which
destinations took most of it, and whether the pattern looks automated or
hand-typed.

```
  chainwatch  ·  outgoing transfers
  ──────────────────────────────────────────────────────────────────────────
  address    TNPeeaaFB7K9cmo4uQpcSSTvxSLwGUyvRK
  window     02 Nov 09:14 → 30 Nov 11:52   (28d 2h)
  transfers  64
  generated  30 Nov 12:03 UTC

  TOKENS
  ──────────────────────────────────────────────────────────────────────────
  token  chain  count        total    largest    median
  USDT   TRON      58   412 500.5     50 000     2 500
  USDC   TRON       6       8 400      3 000     1 200

  TOP DESTINATIONS  ·  USDT
  ──────────────────────────────────────────────────────────────────────────
  #  address          count       total   share
  1  TJRabP…jpRTv8       21   310 000     75.2%  █████████████▌
  2  TLa2f6…5wYjU7        9    61 250     14.8%  ██▋
  3  TWd4Wr…8nUqLk        7    24 000      5.8%  █
  4  TKzxdS…yK4trz        5     9 750      2.4%  ▍
  5  TNVmPx…3bQrW2        3     4 900      1.2%  ▏

  SIGNALS
  ──────────────────────────────────────────────────────────────────────────
  concentration   top 1 75.2%   top 5 99.4%   across 14 destinations
  round amounts   27 of 64  (42%)             whole token units, no fraction
  busiest stretch 9 in 1h                     from 29 Nov 03:10
  longest quiet   4d 6h                       after 12 Nov 19:40

  RECENT
  ──────────────────────────────────────────────────────────────────────────
  when          chain     amount  token  to               tx
  30 Nov 11:52  TRON      25 000  USDT   TJRabP…jpRTv8    3f8c1a…5c4b
  30 Nov 10:07  TRON       5 000  USDT   TJRabP…jpRTv8    a1b2c3…f809
  …
```

## Sanctions screening

Every address in a report is checked against the OFAC Specially Designated
Nationals list, which the US Treasury publishes as a plain CSV, free and
without credentials. The list carries digital currency addresses in the
remarks of a designation, a few hundred of them across XBT, ETH, TRX and
USDT, so the whole thing fits in memory and the lookup is a map.

```
  SANCTIONS MATCH
  ──────────────────────────────────────────────────────────────────────
  This address is itself on the OFAC list.
    BANK MARKAZI JOMHOURI ISLAMI IRAN  ·  TRX  ·  IRAN, SDGT, IRGC, IFSR
```

Both the address being looked at and every counterparty are screened. The
subject is checked separately on purpose: a designated wallet is not its own
counterparty, and screening only the transfers reports "no matches" on the
one address that matters most.

The copy is cached for a day in the user cache directory. If a refresh fails
the cached list is used and the report says it may be out of date, because
screening against last week's list beats not screening, as long as the reader
knows which they are holding. Turn the check off with `-no-screen`.

This is not a compliance product. A real screening pipeline weighs indirect
exposure, hop distance and attribution from several providers. This answers
one narrow question, whether an address appears on the list by itself, and
says so in those words.

## Why

I work on payment systems, and the question "where did this wallet send money
and how concentrated is it" comes up often enough that doing it by hand in
three explorer tabs got old. The explorers all answer it, each in their own
dialect, and none of them adds the numbers up.

It is also where I went to get comfortable with Go concurrency on something
real rather than on an exercise.

## Install

```sh
go install github.com/Persik17/chainwatch/cmd/chainwatch@latest
```

Or build it:

```sh
make build        # bin/chainwatch
make test         # go test ./...
make race         # go test -race ./...
```

Or run it in Docker, no toolchain required:

```sh
docker build -t chainwatch .
docker run --rm -e ETHERSCAN_API_KEY chainwatch TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t
```

The image is multi-stage: a static `CGO_ENABLED=0` binary on
`distroless/static`, running as a non-root user, with no shell and no package
manager inside. `docker build --target test .` runs vet and the test suite
instead of producing an image.

## Usage

```sh
chainwatch TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t
chainwatch -days 30 -token USDT 0xdac17f958d2ee523a2206206994597c13d831ec7
chainwatch -chains ethereum,polygon -top 10 0xdac1…
chainwatch -json TR7NHq… | jq '.report.top_counterparties'
```

| Flag | Default | Meaning |
|---|---|---|
| `-limit` | 100 | transfers to fetch per chain |
| `-days` | 0 | only the last N days, 0 means no bound |
| `-token` | all | contract addresses for an exact match, or tickers to match on symbol |
| `-chains` | ethereum | which EVM chains to query: ethereum, optimism, scroll, celo, lisk |
| `-top` | 5 | destinations to list |
| `-timeout` | 20s | per provider |
| `-rps` | 4 | requests per second per provider |
| `-json` | off | machine readable output |
| `-no-style` | off | never emit escape codes |
| `-no-screen` | off | skip the OFAC sanctions check |
| `-v` | off | log each provider call to stderr |

Exit code is `0` when every source answered, `2` when some did not, `1` on a
real error. The `2` matters in a script: "nothing left this wallet" and "one
explorer was down so I do not know" are different answers and should not look
the same.

### Keys

There are none. Every source this reads is a public endpoint that answers
anonymous requests, and that was a design constraint rather than a happy
accident: a tool that needs a signup before it shows you anything does not
get used, least of all by the person who installed it to answer one question.

`TRON_PRO_API_KEY` is the single optional variable, and it only raises
TronGrid's rate limit.

## Design

### Strategy, one per explorer

Every explorer disagrees about almost everything that matters: base URL, how
the address is passed, whether outgoing transfers can be filtered server side,
whether a timestamp is seconds or milliseconds, where the token decimals
live, and what an empty result looks like. `provider.Provider` is the one
thing they have in common, and each implementation is a description of one
API and nothing else.

Metrics and rendering never learn which chain a transfer came from beyond the
label in a column.

### Decorators for the behaviour that is not the explorer's business

Retries, rate limiting, timeouts, uniform filtering and logging are not part
of "how Tronscan formats a timestamp", so they do not live in the strategy.
They wrap it:

```go
p = provider.WithClientSideFilter(p)   // every strategy honours every flag
p = provider.WithLogging(p, logger)    // one line per call
p = provider.WithTimeout(p, timeout)   // one slow explorer is not everyone's problem
```

`WithClientSideFilter` is the one that earns the pattern. TronGrid filters
direction and time range server side through `only_from` and `min_timestamp`.
The Etherscan family does neither: `tokentx` returns both directions, takes
at most one contract address, and bounds a range by block number rather than
by time. Without the wrapper, `-days 30` would mean different things
depending on which chain the address happened to be on.

### Factory in its own package

`internal/registry` builds the strategies an address can use and records the
ones it skipped, with a reason. It lives apart from `internal/provider`
because it imports every implementation and every implementation imports the
interface: putting the wiring next to the interface would make that a cycle.

### Partial failure is a result, not an error

One explorer being down, rate limited, or newly behind a paywall must not
cost you the chains that did answer. A failing provider contributes an entry
to `Failures`, the run continues, and the report ends with an INCOMPLETE
section naming what is missing. A total built from two chains out of three is
a different number than one built from three, and the reader has to be told
which one they are holding.

### Money is never a float

Amounts stay `big.Int` in minor units from the moment they are parsed until
the moment they are printed. `0.1 + 0.2` is exact here because it is
`100000 + 200000`. The only division in the codebase is the percentage in
`Amount.Share`, and that result is a presentation number that is never added
back to anything.

Display and machine formats are separate. `Amount.String` is a plain decimal
that any parser reads, and that is what goes into `-json`; the thousands
separators are applied by the renderer, where a human is looking at them. A
JSON field with a space inside the number is a field nobody can use.

Amounts of different tokens are never summed either. A total mixing USDT and
DAI is not a number, it is a category error that happens to compile, so every
value-based figure is computed per token and the counterparty breakdown names
the token it is about.

### Monochrome on purpose

Colour in a terminal is a bet about the reader's palette that is wrong often
enough to matter: the same green is invisible on a light background and
shouting on a dark one. Weight, spacing and rule lines carry the hierarchy
instead. The only escape codes emitted are bold and dim, and both are dropped
when stdout is not a terminal, so a redirect produces plain text rather than
a file full of escape sequences.

Column widths are measured in runes, not bytes. A table laid out on `len()`
falls apart the first time an address is shortened with an ellipsis.

### No dependencies

`go.mod` has no `require` block. Concurrency, the token bucket, the backoff
and the table layout are about two hundred lines in total, and writing them
is cheaper than auditing four modules and their transitive trees for a tool
that reads public APIs. It also means the Docker image has nothing in it but
the binary.

## Data sources

| Chain | API | Notes |
|---|---|---|
| Sanctions | OFAC SDN `sdn.csv` | free, no key, cached for a day |
| TRON | TronGrid `/v1/accounts/{addr}/transactions/trc20` | `only_from` and `min_timestamp` filter server side, page size caps at 200 |
| EVM | Blockscout `/api/v2/addresses/{addr}/token-transfers` | one public instance per network, `filter=from` filters server side, 50 per page |

**TronGrid rather than Tronscan**, because it takes `only_from`: "what left
this wallet" is then a question the server answers instead of a client-side
scan over a list capped at ten thousand rows.

**Blockscout rather than the Etherscan family**, because of the key. Etherscan
V2 needs one for every chain and puts BNB Smart Chain behind a paid tier,
which turns a public-ledger reader into something you have to register for.
The public Blockscout instances answer anonymous requests and expose the same
`filter=from` idea as TronGrid.

The chain list was built by request rather than from a directory, and probed
with this tool's own User-Agent rather than a browser's. That distinction
turned out to matter: Linea's instance answers a browser with JSON and
anything else with an HTML challenge page, so it is not on the list. Several
other networks advertise an instance that then refuses anonymous traffic
outright, and a few redirect to a different host. The five in
`blockscout.Known()` are the ones that answered.

## Known limits

- **One page per chain.** This answers "what left this wallet recently", so
  pagination is deliberately absent. It is not a tool for full history.
- **No EIP-55 checksum on EVM addresses.** That needs keccak256, which is not
  in the standard library, and pulling a dependency in to catch a class of
  typo the explorer rejects anyway is a bad trade. TRON gets full base58check
  validation, because that only needs sha256.
- **A ticker filter matches on the symbol the explorer reports, and symbols
  are not unique.** Nothing stops a worthless contract from calling itself
  USDT. There is deliberately no hardcoded catalog of contract addresses
  here, because shipping one means shipping a list that can be wrong, and a
  wrong address produces an empty result that looks like an answer. Pass a
  contract address to `-token` when the answer has to be exact.
- **Tokens with no metadata are dropped.** A transfer whose contract reports
  no decimals cannot be denominated, and guessing eighteen would print a
  confident number that means nothing. In practice these are airdropped
  tokens nobody asked for.
- **Native coin transfers are not covered**, only token transfers.

## Tests

```sh
make test     # unit tests
make race     # the concurrency ones under the race detector
make cover    # coverage summary
make lint     # golangci-lint
```

There is no network in the test suite. Every provider test runs against an
`httptest` server fed from the recorded responses in `testdata/`, including
the awkward ones: a TronGrid error that is sometimes a string and sometimes
an object, a Blockscout row whose token reports `"decimals": null`, another
where the token is missing decimals but the transfer has them, and an
approval event mixed in with the transfers.
