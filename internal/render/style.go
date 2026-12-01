// Package render prints the report.
//
// The design is monochrome on purpose. Colour in a terminal tool is a bet
// about the reader's palette that is wrong often enough to matter: the same
// green is invisible on a Solarized Light background and shouting on a black
// one. Weight, spacing and rule lines carry the hierarchy instead, so the
// output reads the same in every terminal, in a pager, and pasted into a
// chat window. The only escape codes used are bold and dim, and both are
// dropped when the output is not a terminal.
package render

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// ANSI sequences, deliberately the smallest possible set.
const (
	ansiReset = "\x1b[0m"
	ansiBold  = "\x1b[1m"
	ansiDim   = "\x1b[2m"
)

// Style decides whether escape codes are emitted at all.
type Style struct {
	enabled bool
}

// NewStyle builds a style.
func NewStyle(enabled bool) Style { return Style{enabled: enabled} }

// DetectTTY reports whether f is a terminal.
//
// When it is not, styling is dropped: a redirect into a file or a pipe into
// grep should produce plain text, not a file full of escape sequences. This
// is the character-device check rather than a dependency on a tty library.
func DetectTTY(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// Bold emphasises a run of text.
func (s Style) Bold(v string) string {
	if !s.enabled || v == "" {
		return v
	}
	return ansiBold + v + ansiReset
}

// Dim de-emphasises a run of text.
func (s Style) Dim(v string) string {
	if !s.enabled || v == "" {
		return v
	}
	return ansiDim + v + ansiReset
}

// width counts display cells, which is runes rather than bytes. A table laid
// out on len() falls apart the moment an address is shortened with an ellipsis.
func width(s string) int { return utf8.RuneCountInString(s) }

// pad extends s to n cells, on the given side.
func pad(s string, n int, right bool) string {
	gap := n - width(s)
	if gap <= 0 {
		return s
	}
	fill := strings.Repeat(" ", gap)
	if right {
		return fill + s
	}
	return s + fill
}

// prettyNum inserts a thin gap every three digits of the integer part.
//
// The renderer does this rather than the domain: metrics and JSON carry
// plain decimals that a parser can read, and the separators exist only
// where a human is looking at them.
func prettyNum(s string) string {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")

	whole, frac, hasFrac := strings.Cut(s, ".")
	for _, r := range whole {
		if r < '0' || r > '9' {
			return s // not a number, leave it alone
		}
	}

	out := group(whole)
	if hasFrac {
		out += "." + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

// group is prettyNum's inner loop, kept separate so it can be tested on
// integers alone.
func group(s string) string {
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	lead := len(s) % 3
	if lead > 0 {
		b.WriteString(s[:lead])
	}
	for i := lead; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// rule draws a horizontal line.
func rule(n int) string { return strings.Repeat("─", n) }

// bar draws a proportion with block characters, which is the only graphic
// that survives a monochrome terminal intact. Eighth blocks give the bar a
// resolution of one eighth of a cell rather than one whole cell.
func bar(pct float64, cells int) string {
	if pct <= 0 || cells <= 0 {
		return ""
	}
	if pct > 100 {
		pct = 100
	}

	eighths := int(pct / 100 * float64(cells) * 8)
	full := eighths / 8
	rest := eighths % 8

	var b strings.Builder
	b.WriteString(strings.Repeat("█", full))
	if rest > 0 && full < cells {
		// U+258F is one eighth of a cell and they widen to U+2589 at seven.
		b.WriteRune([]rune("▏▎▍▌▋▊▉")[rest-1])
	}
	return b.String()
}

// humanDuration prints a span the way a person says it out loud.
func humanDuration(d time.Duration) string {
	if d <= 0 {
		return "0m"
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		h := int(d.Hours())
		m := int(d.Minutes()) % 60
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh %dm", h, m)
	default:
		days := int(d.Hours()) / 24
		h := int(d.Hours()) % 24
		if h == 0 {
			return fmt.Sprintf("%dd", days)
		}
		return fmt.Sprintf("%dd %dh", days, h)
	}
}

// stamp is the one timestamp format used everywhere in the output.
func stamp(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.UTC().Format("02 Jan 15:04")
}

// table lays out aligned columns without touching text/tabwriter, which
// measures in bytes and would be thrown off by the ellipsis and block
// characters this output uses.
type table struct {
	cols []column
	rows [][]string
}

type column struct {
	title string
	right bool
}

func (t *table) add(cells ...string) {
	t.rows = append(t.rows, cells)
}

// widths measures every column, header included.
func (t *table) widths() []int {
	widths := make([]int, len(t.cols))
	for i, c := range t.cols {
		widths[i] = width(c.title)
	}
	for _, row := range t.rows {
		for i, cell := range row {
			if i < len(widths) && width(cell) > widths[i] {
				widths[i] = width(cell)
			}
		}
	}
	return widths
}

// totalWidth is what the section rule above the table has to span, so that a
// wide column never pokes out past the line that is supposed to bound it.
func (t *table) totalWidth() int {
	n := 0
	for _, w := range t.widths() {
		n += w + 2
	}
	if n >= 2 {
		n -= 2
	}
	return n
}

func (t *table) render(w io.Writer, s Style, indent string) {
	widths := t.widths()

	head := make([]string, len(t.cols))
	for i, c := range t.cols {
		head[i] = pad(c.title, widths[i], c.right)
	}
	fmt.Fprintln(w, indent+s.Dim(strings.TrimRight(strings.Join(head, "  "), " ")))

	for _, row := range t.rows {
		cells := make([]string, 0, len(t.cols))
		for i := range t.cols {
			var v string
			if i < len(row) {
				v = row[i]
			}
			cells = append(cells, pad(v, widths[i], t.cols[i].right))
		}
		fmt.Fprintln(w, indent+strings.TrimRight(strings.Join(cells, "  "), " "))
	}
}

// plural is the smallest possible rule: enough for the two words this output
// ever counts, and not a dependency on an inflection library.
func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
