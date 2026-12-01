package render

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Persik17/chainwatch/internal/collect"
	"github.com/Persik17/chainwatch/internal/core"
	"github.com/Persik17/chainwatch/internal/metrics"
)

const (
	pageWidth  = 74
	maxWidth   = 110
	indent     = "  "
	recentRows = 12
	maxTokens  = 8
)

// Hit is one counterparty found on a sanctions list.
type Hit struct {
	Address   string
	Chain     string
	Network   string
	Name      string
	Programs  []string
	Transfers int
	Total     string
}

// Screening is what the sanctions check produced, including whether it ran.
type Screening struct {
	Available bool
	Source    string
	Retrieved time.Time
	Stale     bool
	Entries   int
	Checked   int
	Error     string
	Subject   []Hit
	Hits      []Hit
}

// Input is everything the report prints.
//
// A struct rather than five positional arguments: the list grew twice while
// this was being written, and each time every call site had to be edited to
// pass a value it did not care about.
type Input struct {
	Report    metrics.Report
	Transfers []core.Transfer
	Failures  []collect.Failure
	Screening Screening
}

// Report prints the whole thing: header, sanctions, tokens, destinations,
// signals, and the most recent transfers.
func Report(w io.Writer, in Input, s Style) {
	rep, transfers, failures := in.Report, in.Transfers, in.Failures

	header(w, rep, s)
	sanctions(w, in.Screening, s)

	if rep.Transfers == 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, indent+s.Dim("No "+flowOr(rep.Flow)+" transfers found."))
		if rep.Flow == "outgoing" {
			fmt.Fprintln(w, indent+s.Dim("A wallet that only receives shows up empty here; try -direction in."))
		}
		fmt.Fprintln(w)
		warnings(w, failures, s)
		return
	}

	tokens(w, rep, s)
	destinations(w, rep, s)
	signals(w, rep, s)
	recent(w, rep, transfers, s)
	warnings(w, failures, s)
}

// section draws a heading and the rule under it. The rule spans the widest
// of the page default and the table that follows, so a column full of
// eighteen-decimal meme coin totals never pokes out past the line that is
// supposed to bound it.
func section(w io.Writer, title string, s Style, contentWidth int) {
	n := pageWidth
	if contentWidth > n {
		n = contentWidth
	}
	if n > maxWidth {
		n = maxWidth
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, indent+s.Bold(strings.ToUpper(title)))
	fmt.Fprintln(w, indent+s.Dim(rule(n)))
}

func header(w io.Writer, rep metrics.Report, s Style) {
	fmt.Fprintln(w)
	fmt.Fprintln(w, indent+s.Bold("chainwatch")+s.Dim("  ·  "+flowOr(rep.Flow)+" transfers"))
	fmt.Fprintln(w, indent+s.Dim(rule(pageWidth)))

	line := func(label, value string) {
		fmt.Fprintln(w, indent+s.Dim(pad(label, 11, false))+value)
	}

	line("address", rep.Address)
	if rep.Transfers > 0 {
		line("window", fmt.Sprintf("%s → %s   %s",
			stamp(rep.Window.First), stamp(rep.Window.Last),
			s.Dim("("+humanDuration(rep.Window.Span)+")")))
	}
	line("transfers", strconv.Itoa(rep.Transfers))
	line("generated", stamp(rep.GeneratedAt)+" UTC")
}

func tokens(w io.Writer, rep metrics.Report, s Style) {
	t := &table{cols: []column{
		{title: "token"},
		{title: "chain"},
		{title: "count", right: true},
		{title: "total", right: true},
		{title: "largest", right: true},
		{title: "median", right: true},
	}}
	shown := rep.Tokens
	if len(shown) > maxTokens {
		shown = shown[:maxTokens]
	}
	for _, ts := range shown {
		t.add(ts.Token.Label(), ts.Chain, strconv.Itoa(ts.Count),
			prettyNum(ts.Total), prettyNum(ts.Largest), prettyNum(ts.Median))
	}

	section(w, "tokens", s, t.totalWidth())
	t.render(w, s, indent)

	if rest := len(rep.Tokens) - len(shown); rest > 0 {
		fmt.Fprintln(w, indent+s.Dim(fmt.Sprintf("… and %d more %s", rest, plural(rest, "token"))))
	}
}

func destinations(w io.Writer, rep metrics.Report, s Style) {
	if len(rep.TopCounterparties) == 0 {
		return
	}
	t := &table{cols: []column{
		{title: "#", right: true},
		{title: "address"},
		{title: "count", right: true},
		{title: "total", right: true},
		{title: "share", right: true},
		{title: ""},
	}}
	for i, c := range rep.TopCounterparties {
		t.add(
			strconv.Itoa(i+1),
			core.ShortAddr(c.Address),
			strconv.Itoa(c.Count),
			prettyNum(c.Total),
			fmt.Sprintf("%.1f%%", c.SharePct),
			bar(c.SharePct, 18),
		)
	}

	section(w, partyHeading(rep.Flow)+"  ·  "+rep.DominantToken.Label(), s, t.totalWidth())
	t.render(w, s, indent)
}

func signals(w io.Writer, rep metrics.Report, s Style) {
	section(w, "signals", s, 0)

	line := func(label, value, note string) {
		// pad sets a minimum, not a maximum, so a value longer than the
		// column still needs a gap before the note.
		row := indent + s.Dim(pad(label, 16, false)) + pad(value, 30, false) + "  "
		if note != "" {
			row += s.Dim(note)
		}
		fmt.Fprintln(w, strings.TrimRight(row, " "))
	}

	line("concentration",
		fmt.Sprintf("top 1 %.1f%%   top 5 %.1f%%", rep.Top1SharePct, rep.Top5SharePct),
		fmt.Sprintf("across %d destinations", rep.UniqueCounterparties))

	line("round amounts",
		fmt.Sprintf("%d of %d  (%.0f%%)", rep.RoundAmounts, rep.Transfers, rep.RoundAmountPct),
		"whole token units, no fraction")

	line("busiest stretch",
		fmt.Sprintf("%d in %s", rep.Burst.Count, humanDuration(rep.Burst.Window)),
		"from "+stamp(rep.Burst.StartedAt))

	if rep.Window.LongestGap > 0 {
		line("longest quiet",
			humanDuration(rep.Window.LongestGap),
			"after "+stamp(rep.Window.GapStarted))
	}
}

func recent(w io.Writer, rep metrics.Report, transfers []core.Transfer, s Style) {
	if len(transfers) == 0 {
		return
	}
	t := &table{cols: []column{
		{title: "when"},
		{title: "chain"},
		{title: "amount", right: true},
		{title: "token"},
		{title: partyColumn(rep.Flow)},
		{title: "tx"},
	}}

	shown := transfers
	if len(shown) > recentRows {
		shown = shown[:recentRows]
	}
	for _, tr := range shown {
		t.add(
			stamp(tr.Timestamp),
			tr.Chain,
			prettyNum(tr.AmountText),
			tr.Token.Label(),
			core.ShortAddr(tr.Counterparty),
			core.ShortHash(tr.TxHash),
		)
	}

	section(w, "recent", s, t.totalWidth())
	t.render(w, s, indent)

	if len(transfers) > recentRows {
		fmt.Fprintln(w, indent+s.Dim(fmt.Sprintf("… and %d more", len(transfers)-recentRows)))
	}
}

// warnings is the last thing printed and the most important when it is not
// empty: a report built from two chains out of three is a different number
// than the same report built from three, and the reader has to know which
// one they are looking at.
func warnings(w io.Writer, failures []collect.Failure, s Style) {
	if len(failures) == 0 {
		fmt.Fprintln(w)
		return
	}

	section(w, "incomplete", s, 0)
	fmt.Fprintln(w, indent+"These sources did not answer, so the totals above are partial.")
	fmt.Fprintln(w)

	for _, f := range failures {
		fmt.Fprintln(w, indent+s.Dim(pad(f.Provider, 22, false))+f.Error)
	}
	fmt.Fprintln(w)
}

// Skip is a provider that was never attempted, and why.
//
// Declared here rather than taking registry.Skip so that render depends on
// nothing but the domain: the renderer should not need to import the wiring
// package to print one line.
type Skip struct {
	Provider string
	Reason   string
}

// Skips prints the providers that were never attempted.
func Skips(w io.Writer, skips []Skip, s Style) {
	if len(skips) == 0 {
		return
	}
	for _, sk := range skips {
		fmt.Fprintln(w, indent+s.Dim("skipped  "+pad(sk.Provider, 22, false)+sk.Reason))
	}
}

// Hints prints advisory lines under a report, for the cases where an empty
// result is explainable rather than final.
func Hints(w io.Writer, lines []string, s Style) {
	if len(lines) == 0 {
		return
	}
	for _, l := range lines {
		fmt.Fprintln(w, indent+s.Dim(l))
	}
	fmt.Fprintln(w)
}

// flowOr keeps an older report that has no flow field readable.
func flowOr(flow string) string {
	if flow == "" {
		return "outgoing"
	}
	return flow
}

// partyHeading names the counterparty section for the direction being shown.
// "Top destinations" is wrong for money arriving, and a heading that is wrong
// is worse than one that is generic.
func partyHeading(flow string) string {
	switch flow {
	case "incoming":
		return "top sources"
	case "all":
		return "top counterparties"
	default:
		return "top destinations"
	}
}

func partyColumn(flow string) string {
	switch flow {
	case "incoming":
		return "from"
	case "all":
		return "party"
	default:
		return "to"
	}
}

// sanctions prints the screening result.
//
// Placed directly under the header on purpose. A match is the one thing in
// this report that changes what the reader does next, so it goes where they
// are already looking rather than below four tables.
func sanctions(w io.Writer, sc Screening, s Style) {
	switch {
	case sc.Error != "":
		fmt.Fprintln(w)
		fmt.Fprintln(w, indent+s.Dim("sanctions  screening unavailable: "+sc.Error))
		return

	case !sc.Available:
		return

	case len(sc.Hits) == 0 && len(sc.Subject) == 0:
		note := fmt.Sprintf("sanctions  %d addresses screened against %d OFAC entries, no matches",
			sc.Checked, sc.Entries)
		if sc.Stale {
			note += ", list may be out of date"
		}
		fmt.Fprintln(w)
		fmt.Fprintln(w, indent+s.Dim(note))
		return
	}

	section(w, "sanctions match", s, 0)

	if len(sc.Subject) > 0 {
		fmt.Fprintln(w, indent+s.Bold("This address is itself on the OFAC list."))
		for _, h := range sc.Subject {
			fmt.Fprintln(w, indent+"  "+h.Name+s.Dim("  ·  "+h.Network+
				"  ·  "+strings.Join(h.Programs, ", ")))
		}
		fmt.Fprintln(w)
	}

	if len(sc.Hits) > 0 {
		fmt.Fprintln(w, indent+s.Bold(fmt.Sprintf(
			"%d of %d counterparties appear on the OFAC list.", len(sc.Hits), sc.Checked)))
	}
	if sc.Stale {
		fmt.Fprintln(w, indent+s.Dim("The list could not be refreshed and may be out of date."))
	}
	if len(sc.Hits) > 0 {
		fmt.Fprintln(w)
	}

	for _, h := range sc.Hits {
		fmt.Fprintln(w, indent+s.Bold(core.ShortAddr(h.Address))+"  "+h.Name)

		detail := fmt.Sprintf("%s · %s · %d transfer", h.Network, h.Chain, h.Transfers)
		if h.Transfers != 1 {
			detail += "s"
		}
		if h.Total != "" {
			detail += " · " + h.Total
		}
		if len(h.Programs) > 0 {
			detail += " · " + strings.Join(h.Programs, ", ")
		}
		fmt.Fprintln(w, indent+"  "+s.Dim(detail))
	}

	fmt.Fprintln(w)
	// Said plainly because the opposite is a tempting thing to assume from
	// a tool that prints a bold heading.
	fmt.Fprintln(w, indent+s.Dim("A match means the address itself is designated. This checks direct"))
	fmt.Fprintln(w, indent+s.Dim("matches only, not exposure through intermediaries."))
}
