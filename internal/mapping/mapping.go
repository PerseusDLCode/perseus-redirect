// Package mapping loads the Perseus text-id/ABO -> CTS URN table exported
// from the P4 spreadsheet (data/perseus-mapping.csv).
package mapping

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Row is one mapping from the spreadsheet.
type Row struct {
	PerseusID string // "1999.01.0133" or "1999.01.0144:speech=21"; may be empty
	ABO       string // "tlg,0012,001"; may be empty
	URN       string
	Language  string // as written in the sheet: "Greek", "English", ...
	Sheet     string
	Line      int
}

// WorkVote is a candidate work URN for an ABO, with how many rows support it.
type WorkVote struct {
	URN   string
	Votes int
}

type Mapping struct {
	Rows     []Row
	Problems []string // data issues worth fixing in the spreadsheet

	byID       map[string]Row             // lower-cased perseus_id -> row
	defaultSub map[string]Row             // base id that only appears with subdocuments -> its first one
	subKeys    map[string]map[string]bool // base id -> subdocument keys ("speech")
	abo        map[string][]WorkVote
}

var (
	textIDRe = regexp.MustCompile(`^\d{4}\.\d{2}\.\d{4}$`)
	urnRe    = regexp.MustCompile(`^urn:cts:[A-Za-z0-9]+:[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+){1,2}$`)
)

// TextIDPattern reports whether s looks like the numeric part of a Perseus
// text id ("1999.01.0133").
func TextIDPattern(s string) bool { return textIDRe.MatchString(s) }

// Parse reads the CSV. It only fails on a structurally broken file; bad rows
// are skipped and recorded in Problems.
func Parse(r io.Reader) (*Mapping, error) {
	cr := csv.NewReader(r)
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("read header: %w", err)
	}
	col := map[string]int{}
	for i, h := range header {
		col[strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))] = i
	}
	for _, name := range []string{"perseus_id", "abo", "cts_urn", "language", "sheet"} {
		if _, ok := col[name]; !ok {
			return nil, fmt.Errorf("missing column %q", name)
		}
	}

	m := &Mapping{byID: map[string]Row{}, defaultSub: map[string]Row{}, subKeys: map[string]map[string]bool{}, abo: map[string][]WorkVote{}}
	subs := map[string][]Row{}
	aboVotes := map[string]map[string]int{}
	aboOrder := map[string][]string{}
	for line := 2; ; line++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		row := Row{
			PerseusID: strings.TrimSpace(rec[col["perseus_id"]]),
			ABO:       strings.ToLower(strings.ReplaceAll(rec[col["abo"]], " ", "")),
			URN:       strings.TrimSpace(rec[col["cts_urn"]]),
			Language:  strings.TrimSpace(rec[col["language"]]),
			Sheet:     strings.TrimSpace(rec[col["sheet"]]),
			Line:      line,
		}
		if !urnRe.MatchString(row.URN) {
			m.problem(row, "cts_urn %q is not a work- or version-level CTS URN", row.URN)
			continue
		}
		m.Rows = append(m.Rows, row)

		if row.PerseusID != "" {
			base, _, hasSub := strings.Cut(row.PerseusID, ":")
			if !textIDRe.MatchString(base) {
				m.problem(row, "perseus_id %q is not a Perseus text id", row.PerseusID)
			} else {
				key := strings.ToLower(row.PerseusID)
				if prev, dup := m.byID[key]; dup {
					if !strings.EqualFold(prev.URN, row.URN) {
						m.problem(row, "perseus_id %s also maps to %s on line %d; keeping line %d", row.PerseusID, prev.URN, prev.Line, prev.Line)
					}
				} else {
					m.byID[key] = row
					if hasSub {
						subs[base] = append(subs[base], row)
						if m.subKeys[base] == nil {
							m.subKeys[base] = map[string]bool{}
						}
						m.subKeys[base][subKey(row.PerseusID[len(base)+1:])] = true
					}
				}
			}
		}

		if row.ABO != "" {
			work := WorkURN(row.URN)
			if aboVotes[row.ABO] == nil {
				aboVotes[row.ABO] = map[string]int{}
			}
			if aboVotes[row.ABO][work] == 0 {
				aboOrder[row.ABO] = append(aboOrder[row.ABO], work)
			}
			aboVotes[row.ABO][work]++
		}
	}

	// A bare base id ("1999.01.0144") whose rows all carry subdocuments
	// (one row per speech) goes to its first subdocument, which is where the
	// old reader opened the volume.
	for base, rows := range subs {
		if _, ok := m.byID[base]; ok {
			continue
		}
		sort.SliceStable(rows, func(i, j int) bool { return subLess(rows[i].PerseusID, rows[j].PerseusID) })
		m.defaultSub[base] = rows[0]
	}

	for abo, works := range aboOrder {
		votes := make([]WorkVote, 0, len(works))
		for _, w := range works {
			votes = append(votes, WorkVote{URN: w, Votes: aboVotes[abo][w]})
		}
		sort.SliceStable(votes, func(i, j int) bool { return votes[i].Votes > votes[j].Votes })
		if len(votes) > 1 {
			var minority []string
			for _, v := range votes[1:] {
				minority = append(minority, fmt.Sprintf("%s (%d)", v.URN, v.Votes))
			}
			m.Problems = append(m.Problems, fmt.Sprintf("abo %s maps to more than one work: %s (%d), %s",
				abo, votes[0].URN, votes[0].Votes, strings.Join(minority, ", ")))
		}
		m.abo[abo] = votes
	}
	sort.Strings(m.Problems)
	return m, nil
}

func (m *Mapping) problem(r Row, format string, args ...any) {
	m.Problems = append(m.Problems, fmt.Sprintf("%s line %d: %s", r.Sheet, r.Line, fmt.Sprintf(format, args...)))
}

// LookupText finds the row for a Perseus text id given as its ":"-separated
// tokens (["1999.01.0144", "speech=21", "section=3"]). The longest matching
// prefix wins, so a passage suffix never gets in the way of a subdocument.
//
// A volume listed only by subdocument (one row per speech) resolves to its
// first subdocument when the request names none. A request naming one the
// sheet doesn't have ("book=1" where the sheet has "book=Matthew") stays
// unresolved rather than landing on a different text.
func (m *Mapping) LookupText(tokens []string) (Row, bool) {
	for n := len(tokens); n >= 1; n-- {
		if row, ok := m.byID[strings.ToLower(strings.Join(tokens[:n], ":"))]; ok {
			return row, true
		}
	}
	if len(tokens) == 0 {
		return Row{}, false
	}
	base := strings.ToLower(tokens[0])
	row, ok := m.defaultSub[base]
	if ok && len(tokens) > 1 && m.subKeys[base][subKey(tokens[1])] {
		return Row{}, false
	}
	return row, ok
}

func subKey(token string) string {
	k, _, _ := strings.Cut(token, "=")
	return strings.ToLower(k)
}

// ABOWorks returns the work URNs the spreadsheet maps an ABO ("tlg,0012,001")
// to, most-supported first.
func (m *Mapping) ABOWorks(abo string) []WorkVote { return m.abo[strings.ToLower(abo)] }

// WorkURN drops the version segment from a version-level URN.
func WorkURN(urn string) string {
	i := strings.LastIndex(urn, ":")
	if parts := strings.Split(urn[i+1:], "."); len(parts) >= 3 {
		return urn[:i+1] + parts[0] + "." + parts[1]
	}
	return urn
}

// subLess orders subdocument ids so "speech=2" sorts before "speech=10".
func subLess(a, b string) bool {
	_, av, _ := strings.Cut(a, "=")
	_, bv, _ := strings.Cut(b, "=")
	an, aerr := strconv.Atoi(av)
	bn, berr := strconv.Atoi(bv)
	switch {
	case aerr == nil && berr == nil:
		return an < bn
	case aerr == nil:
		return true
	case berr == nil:
		return false
	}
	return false // keep spreadsheet order among non-numeric subdocuments
}
