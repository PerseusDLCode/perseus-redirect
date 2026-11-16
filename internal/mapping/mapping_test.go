package mapping_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/PerseusDLCode/perseus-redirect/data"
	"github.com/PerseusDLCode/perseus-redirect/internal/mapping"
	"github.com/PerseusDLCode/perseus-redirect/internal/testdata"
)

func TestParse(t *testing.T) {
	_, mp := testdata.Load(t)
	if len(mp.Rows) != 13 {
		t.Errorf("rows = %d, want 13 (one bad URN skipped)", len(mp.Rows))
	}
	want := []string{
		"Reference Works line 15: perseus_id 1999.01.0133 also maps to",
		"Works line 14: cts_urn \"not-a-urn\"",
		"abo tlg,0003,001 maps to more than one work",
	}
	for _, w := range want {
		found := false
		for _, p := range mp.Problems {
			found = found || strings.HasPrefix(p, w)
		}
		if !found {
			t.Errorf("missing problem %q in %q", w, mp.Problems)
		}
	}
	if row, _ := mp.LookupText([]string{"1999.01.0133"}); row.Sheet != "Works" {
		t.Error("first duplicate should win")
	}
	if votes := mp.ABOWorks("TLG,0003,001"); len(votes) != 2 || votes[0].URN != "urn:cts:greekLit:tlg0003.tlg001" || votes[0].Votes != 3 {
		t.Errorf("abo votes = %+v", votes)
	}
}

func TestLookupText(t *testing.T) {
	_, mp := testdata.Load(t)
	for _, c := range []struct {
		tokens []string
		want   string
	}{
		{[]string{"1999.01.0133", "book=1", "card=1"}, "urn:cts:greekLit:tlg0012.tlg001.perseus-grc1"},
		{[]string{"1999.01.0144", "Speech=21", "section=3"}, "urn:cts:greekLit:tlg0540.tlg021.perseus-grc1"},
		{[]string{"1999.01.0144"}, "urn:cts:greekLit:tlg0540.tlg001.perseus-grc1"},
		{[]string{"1999.01.0144", "section=3"}, "urn:cts:greekLit:tlg0540.tlg001.perseus-grc1"},
		{[]string{"1999.01.0144", "speech=99"}, ""},
		{[]string{"1999.99.9999"}, ""},
	} {
		row, ok := mp.LookupText(c.tokens)
		if row.URN != c.want || ok != (c.want != "") {
			t.Errorf("LookupText(%v) = %q, %v; want %q", c.tokens, row.URN, ok, c.want)
		}
	}
}

// The embedded spreadsheet export must load, and must not acquire new
// problems unnoticed: update the expected count when the sheet is fixed.
func TestEmbeddedMapping(t *testing.T) {
	mp, err := mapping.Parse(bytes.NewReader(data.MappingCSV))
	if err != nil {
		t.Fatal(err)
	}
	if len(mp.Rows) < 2000 {
		t.Errorf("only %d rows", len(mp.Rows))
	}
	const knownProblems = 2
	if len(mp.Problems) != knownProblems {
		t.Errorf("%d problems, expected %d:\n%s", len(mp.Problems), knownProblems, strings.Join(mp.Problems, "\n"))
	}
}
