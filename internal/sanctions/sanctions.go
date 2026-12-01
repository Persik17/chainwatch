// Package sanctions screens addresses against the OFAC Specially Designated
// Nationals list.
//
// The list is published by the US Treasury as a plain CSV, free and without
// credentials, and it carries digital currency addresses in the remarks
// column of a designation. There are only a hundred or so such designations,
// covering a few hundred addresses, so the whole thing fits in memory and the
// lookup is a map.
//
// What this is not: a compliance product. A real screening pipeline weighs
// indirect exposure, hop distance and attribution from several providers.
// This answers one narrow question honestly, which is whether an address
// appears on the list by itself, and says so in those words.
package sanctions

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// Entry is one designated address.
type Entry struct {
	Address  string   `json:"address"`
	Network  string   `json:"network"`
	Name     string   `json:"name"`
	Programs []string `json:"programs"`
	EntityID string   `json:"entity_id"`
}

// List is the parsed designation list, indexed by address.
type List struct {
	// Source says where the data came from, for the report footer.
	Source string

	// Retrieved is when the underlying file was downloaded.
	Retrieved time.Time

	// Stale means the download failed and a cached copy was used. A report
	// built on a list that may be weeks old has to say so: the whole value
	// of screening is that the list is current.
	Stale bool

	byAddress map[string][]Entry
	entries   int
}

// ErrNoData means nothing could be loaded, from the network or from cache.
var ErrNoData = errors.New("sanctions: no list available")

// addressRe pulls the designated addresses out of a remarks field.
//
// The remarks are prose, not structure: one designation reads "Website
// suex.io; Digital Currency Address - XBT 12HQ...; alt. Digital Currency
// Address - XBT 1L4n...", fourteen addresses deep. The network tag is part
// of the phrase, which is the only place the chain is recorded at all.
var addressRe = regexp.MustCompile(`Digital Currency Address - ([A-Z0-9]{2,6}) ([A-Za-z0-9]{20,})`)

// Parse reads an OFAC SDN csv and keeps only the designations that carry a
// digital currency address.
func Parse(r io.Reader, source string, retrieved time.Time) (*List, error) {
	cr := csv.NewReader(r)
	// The file is not RFC 4180 clean: fields vary in count between rows and
	// quotes appear inside unquoted fields. Refusing to read it on those
	// grounds would be correct and useless.
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true

	list := &List{
		Source:    source,
		Retrieved: retrieved,
		byAddress: make(map[string][]Entry),
	}

	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			// One malformed row should not cost the other nineteen
			// thousand.
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				continue
			}
			return nil, fmt.Errorf("sanctions: read csv: %w", err)
		}
		if len(rec) < 12 {
			continue
		}

		remarks := rec[11]
		if !strings.Contains(remarks, "Digital Currency Address") {
			continue
		}

		name := clean(rec[1])
		entity := clean(rec[0])
		programs := parsePrograms(rec[3])

		for _, m := range addressRe.FindAllStringSubmatch(remarks, -1) {
			e := Entry{
				Address:  m[2],
				Network:  m[1],
				Name:     name,
				Programs: programs,
				EntityID: entity,
			}
			k := Key(e.Address)
			list.byAddress[k] = append(list.byAddress[k], e)
			list.entries++
		}
	}

	if list.entries == 0 {
		return nil, fmt.Errorf("%w: parsed no addresses", ErrNoData)
	}
	return list, nil
}

// Key normalizes an address for comparison.
//
// EVM addresses are hex and case carries no meaning, so they fold to lower
// case. TRON addresses are base58, where case is data: folding them would
// merge distinct addresses. Getting this backwards in either direction
// produces a screening result that is quietly wrong, which is worse than one
// that is obviously broken.
func Key(address string) string {
	a := strings.TrimSpace(address)
	if strings.HasPrefix(a, "0x") || strings.HasPrefix(a, "0X") {
		return strings.ToLower(a)
	}
	return a
}

// Lookup returns the designations an address appears under, if any.
func (l *List) Lookup(address string) []Entry {
	if l == nil {
		return nil
	}
	return l.byAddress[Key(address)]
}

// Len is how many addresses the list holds.
func (l *List) Len() int {
	if l == nil {
		return 0
	}
	return l.entries
}

// Networks counts the addresses per network tag, for the report footer.
func (l *List) Networks() map[string]int {
	out := map[string]int{}
	if l == nil {
		return out
	}
	for _, entries := range l.byAddress {
		for _, e := range entries {
			out[e.Network]++
		}
	}
	return out
}

// parsePrograms splits the sanctions programs field.
//
// It arrives as "IRAN] [SDGT] [IRGC] [IFSR": the brackets survive the csv
// but the opening one does not, so the separator is what is left of them.
func parsePrograms(s string) []string {
	s = clean(s)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "] [")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.Trim(strings.TrimSpace(p), "[]")
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// clean strips the placeholder OFAC uses for an empty field.
func clean(s string) string {
	s = strings.TrimSpace(s)
	if s == "-0-" {
		return ""
	}
	return s
}
