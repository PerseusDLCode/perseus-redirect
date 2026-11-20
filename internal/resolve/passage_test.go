package resolve

import "testing"

func TestFindChunk(t *testing.T) {
	sections := []string{"1.1.1", "1.1.2", "1.2.1", "5.3.1", "5.4.1", "5.4.2", "5.5.1"}
	books := []string{"1", "2", "5", "6"}
	cards := []string{"1", "49", "101", "160"}
	lettered := []string{"pr", "1", "2a", "2b", "3"}
	cases := []struct {
		name     string
		passages []string
		target   string
		want     string
		ok       bool
	}{
		{"exact", sections, "5.4.2", "5.4.2", true},
		{"coarser than chunks: first chunk under it", sections, "5.4", "5.4.1", true},
		{"finer than chunks: floor", books, "5.4", "5", true},
		{"between card starts: floor", cards, "120", "101", true},
		{"line inside a book's chunk", []string{"1.1", "1.33", "2.1"}, "1.40", "1.33", true},
		{"past the end of a flat text: last chunk", cards, "999", "160", true},
		{"book.line past the last chunk's book", []string{"1.1", "1.33", "2.1"}, "3.5", "", false},
		{"another scheme", []string{"1.327", "2.357", "10.595"}, "514a", "", false},
		{"deeper citation against flat chunks", cards, "50.2", "", false},
		{"empty chunk passage ignored", []string{"", "1.1"}, "1.5", "1.1", true},
		{"only an empty chunk passage", []string{""}, "1.5", "", false},
		{"missing chapter: floor, not next chapter", sections, "5.4.9", "5.4.2", true},
		{"before every chunk", cards, "0", "", false},
		{"non-numeric exact", lettered, "pr", "pr", true},
		{"lettered exact, case-insensitive", lettered, "2B", "2b", true},
		{"lettered by number", lettered, "2", "2a", true},
		{"non-numeric miss", lettered, "preface", "", false},
		{"no passage", sections, "", "", false},
		{"no chunks", nil, "1.1", "", false},
		{"overflowing number", books, "99999999999999999999999", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := FindChunk(c.passages, c.target)
			if got != c.want || ok != c.ok {
				t.Errorf("FindChunk(%v, %q) = %q %v; want %q %v", c.passages, c.target, got, ok, c.want, c.ok)
			}
		})
	}
}

func TestURNPassage(t *testing.T) {
	for in, want := range map[string]string{
		"urn:cts:greekLit:tlg0012.tlg001.perseus-grc2":                   "",
		"urn:cts:greekLit:tlg0012.tlg001.perseus-grc2:":                  "",
		"urn:cts:greekLit:tlg0012.tlg001.perseus-grc2:1.1":               "1.1",
		"urn:cts:greekLit:tlg0012.tlg001.perseus-grc2:1.1-1.10":          "1.1",
		"urn:cts:greekLit:tlg0012.tlg001.perseus-grc2:1.1@μῆνιν[1]-1.10": "1.1",
		"urn:cts:greekLit:tlg0003.tlg001:7.1.":                           "7.1",
	} {
		if got := urnPassage(in); got != want {
			t.Errorf("urnPassage(%q) = %q; want %q", in, got, want)
		}
	}
}
