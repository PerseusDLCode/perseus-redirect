package server

import (
	"testing"

	"github.com/PerseusDLCode/perseus-redirect/internal/testdata"
)

func TestRoute(t *testing.T) {
	idx, mp := testdata.Load(t)
	cases := []struct {
		name, path, query string
		cat               Category
		href              string
		outcome           string
	}{
		// Perseus:text ids, via the spreadsheet.
		{"text id", "/hopper/text", "doc=Perseus:text:1999.01.0133:book=1:card=1", CatRedirect, "/iliad-grc1/", "exact"},
		{"encoded text id", "/hopper/text", "doc=Perseus%3Atext%3A1999.01.0133%3Abook%3D1", CatRedirect, "/iliad-grc1/", "exact"},
		{"double-encoded", "/hopper/text", "doc=Perseus%253Atext%253A1999.01.0133", CatRedirect, "/iliad-grc1/", "exact"},
		{"jsp suffix", "/hopper/text.jsp", "doc=Perseus:text:1999.01.0133", CatRedirect, "/iliad-grc1/", "exact"},
		{"english stays english", "/hopper/text", "doc=Perseus:text:1999.01.0134", CatRedirect, "/iliad-eng4/", "family"},
		{"exact version", "/hopper/text", "doc=Perseus:text:1999.01.0200:book=2", CatRedirect, "/thuc-eng3/", "exact"},
		{"subdocument", "/hopper/text", "doc=Perseus:text:1999.01.0144:speech=21:section=3", CatRedirect, "/lysias21/", "exact"},
		{"bare volume -> first subdocument", "/hopper/text", "doc=Perseus:text:1999.01.0144", CatRedirect, "/lysias1/", "exact"},
		{"unknown subdocument", "/hopper/text", "doc=Perseus:text:1999.01.0144:speech=99", CatUnresolved, "", "unresolved"},
		{"same language, other family", "/hopper/text", "doc=Perseus:text:2008.01.0002", CatRedirect, "/tacitus-other/", "work-language"},
		{"work-level row with language", "/hopper/text", "doc=Perseus:text:2008.01.0003", CatRedirect, "/tacitus-eng1/", "work"},
		{"mapped but not deployed", "/hopper/text", "doc=Perseus:text:2008.01.0004", CatUnresolved, "", "unresolved"},
		{"not in mapping", "/hopper/text", "doc=Perseus:text:1999.04.0057:alphabetic", CatUnresolved, "", "unresolved"},
		{"xmlchunk", "/hopper/xmlchunk", "doc=Perseus:text:1999.01.0133:book=1", CatRedirect, "/iliad-grc1/", "exact"},
		{"cgi-bin ptext", "/cgi-bin/ptext", "doc=Perseus:text:1999.01.0133", CatRedirect, "/iliad-grc1/", "exact"},
		{"relative-link junk", "/citations/text", "doc=Perseus:text:1999.01.0133", CatRedirect, "/iliad-grc1/", "exact"},
		{"double slash", "/hopper//text", "doc=Perseus:text:1999.01.0133", CatRedirect, "/iliad-grc1/", "exact"},
		{"stray space", "/hopper /text", "doc=Perseus:text:1999.01.0133", CatRedirect, "/iliad-grc1/", "exact"},
		{"host in path", "/http:/www.perseus.tufts.edu/hopper/text", "doc=Perseus:text:1999.01.0133", CatRedirect, "/iliad-grc1/", "exact"},

		// CTS URNs.
		{"cts version with passage", "/hopper/text", "doc=urn:cts:greekLit:tlg0003.tlg001.perseus-grc1:4.43.4", CatRedirect, "/thuc-grc2/", "family"},
		{"cts exact beats newer family member", "/hopper/text", "doc=urn:cts:greekLit:tlg0012.tlg001.perseus-grc1:1.1", CatRedirect, "/iliad-grc1/", "exact"},
		{"cts renumbered down", "/hopper/text", "doc=urn:cts:greekLit:tlg0012.tlg001.perseus-grc3", CatRedirect, "/iliad-grc2/", "family"},
		{"cts work", "/hopper/text", "doc=urn:cts:greekLit:tlg0012.tlg001", CatRedirect, "/iliad-grc2/", "work"},
		{"cts unknown language", "/hopper/text", "doc=urn:cts:greekLit:tlg0012.tlg001.perseus-ger1", CatUnresolved, "", "unresolved"},
		{"cts lower-case namespace", "/hopper/text", "doc=urn:cts:greeklit:tlg0012.tlg001.perseus-grc2", CatRedirect, "/iliad-grc2/", "exact"},
		{"texts path", "/texts/urn:cts:latinLit:phi1351.phi005.perseus-eng1", "", CatRedirect, "/tacitus-eng1/", "exact"},
		{"citations path with format", "/citations/urn:cts:latinLit:phi1351.phi005.perseus-eng1:1.1/xml", "", CatRedirect, "/tacitus-eng1/", "exact"},
		{"duplicated prefix", "/citations/urn:cts:greekLit:urn:cts:greekLit:tlg0012.tlg001.perseus-eng1", "", CatRedirect, "/iliad-eng4/", "family"},
		{"cts with perseus id glued on", "/hopper/text", "doc=urn:cts:greekLit:tlg0003.tlg001.perseus-eng1:Perseus:text:1999.01.0160:4:21:4", CatRedirect, "/thuc-eng3/", "family"},
		{"CTS GetPassage", "/hopper/CTS", "request=GetPassage&urn=urn:cts:greekLit:tlg0003.tlg001:7.1", CatRedirect, "/thuc-grc2/", "work"},
		{"query drops search", "/hopper/query", "doc=urn:cts:greekLit:tlg0003.tlg001.perseus-eng3&search=war", CatRedirect, "/thuc-eng3/", "exact"},

		// ABOs.
		{"abo", "/hopper/text", "doc=Perseus:abo:tlg,0012,001", CatRedirect, "/iliad-grc2/", "work"},
		{"abo majority beats stray row", "/hopper/text", "doc=Perseus:abo:tlg,0003,001", CatRedirect, "/thuc-grc2/", "work"},
		{"abo via spreadsheet", "/hopper/text", "doc=Perseus:abo:phi,0588,001:chapter=1", CatRedirect, "/nepos/", "work"},
		{"abo mechanical", "/hopper/text", "doc=Perseus%3Aabo%3Atlg%2C0540%2C021", CatRedirect, "/lysias21/", "work"},

		// Everything else.
		{"reading view, no id", "/cgi-bin/ptext", "lookup=Thuc.+1.1", CatUnresolved, "", "no-identifier"},
		{"tool with doc", "/hopper/nebrowser", "doc=Perseus:text:1999.01.0133", CatGone, "", ""},
		{"morph", "/hopper/morph", "l=lo/gos&la=greek", CatMorph, "", ""},
		{"xmlmorph is an API, not the page", "/hopper/xmlmorph", "lang=greek&lookup=lo/gos", CatGone, "", ""},
		{"root", "/", "", CatHome, "", ""},
		{"hopper root", "/hopper", "redirect=true", CatHome, "", ""},
		{"hopper slash", "/hopper/", "", CatHome, "", ""},
		{"collection", "/hopper/collection", "collection=Perseus:collection:Greco-Roman", CatCollections, "", ""},
		{"elsewhere", "/wp-login.php", "", CatNotFound, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Route(c.path, c.query, idx, mp)
			if d.Category != c.cat || d.Result.Href != c.href || string(d.Result.Outcome) != c.outcome {
				t.Errorf("Route(%q, %q) = %s %q %q; want %s %q %q",
					c.path, c.query, d.Category, d.Result.Href, d.Result.Outcome, c.cat, c.href, c.outcome)
			}
		})
	}
}

func TestRoutePassage(t *testing.T) {
	idx, mp := testdata.Load(t)
	for _, c := range []struct{ path, query, urn, passage string }{
		{"/hopper/text", "doc=urn:cts:greekLit:tlg0003.tlg001.perseus-grc1:4.43.4", "urn:cts:greekLit:tlg0003.tlg001.perseus-grc2", "4.43.4"},
		{"/hopper/CTS", "request=GetPassage&urn=urn:cts:greekLit:tlg0003.tlg001:7.1", "urn:cts:greekLit:tlg0003.tlg001.perseus-grc2", "7.1"},
		{"/citations/urn:cts:latinLit:phi1351.phi005.perseus-eng1:1.1/xml", "", "urn:cts:latinLit:phi1351.phi005.perseus-eng1", "1.1"},
		{"/hopper/text", "doc=urn:cts:greekLit:tlg0012.tlg001.perseus-grc2", "urn:cts:greekLit:tlg0012.tlg001.perseus-grc2", ""},
		// Only CTS URNs carry a passage this server can place.
		{"/hopper/text", "doc=Perseus:text:1999.01.0133:book=1:card=1", "urn:cts:greekLit:tlg0012.tlg001.perseus-grc1", ""},
	} {
		d := Route(c.path, c.query, idx, mp)
		if d.Result.URN != c.urn || d.Result.Passage != c.passage {
			t.Errorf("Route(%q, %q) = %q %q; want %q %q", c.path, c.query, d.Result.URN, d.Result.Passage, c.urn, c.passage)
		}
	}
}

func TestRouteWithoutManifest(t *testing.T) {
	_, mp := testdata.Load(t)
	d := Route("/hopper/text", "doc=Perseus:text:1999.01.0133", nil, mp)
	if d.Category != CatUnresolved || d.ID.Kind == 0 || d.Result.Outcome != "" {
		t.Errorf("got %+v", d)
	}
}
