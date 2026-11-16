package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PerseusDLCode/perseus-redirect/internal/testdata"
)

func TestMorphQuery(t *testing.T) {
	idx, mp := testdata.Load(t)
	cases := []struct {
		name, query, want string // want: encoded query, "" for the bare form
	}{
		{"beta code, default greek", "l=lo/gos", "language=grc&word=lo%2Fgos"},
		{"beta code with accents", "l=ou%29k&la=greek", "language=grc&word=ou%29k"},
		{"diaeresis plus survives", "l=a%29i+dw%3Ds&la=greek", "language=grc&word=a%29i%2Bdw%3Ds"},
		{"encoded space becomes plus", "l=a%29i%20dw%3Ds", "language=grc&word=a%29i%2Bdw%3Ds"},
		{"unicode", "l=%CE%BB%CF%8C%CE%B3%CE%BF%CF%82&la=grc", "language=grc&word=%CE%BB%CF%8C%CE%B3%CE%BF%CF%82"},
		{"utf-8 read as latin-1", "l=%C3%8E%C2%BB%C3%8F%C2%8C%C3%8E%C2%B3%C3%8E%C2%BF%C3%8F%C2%82", "language=grc&word=%CE%BB%CF%8C%CE%B3%CE%BF%CF%82"},
		{"latin-1 bytes", "l=caf%E9&la=la", "language=lat&word=caf%C3%A9"},
		{"lookup alias", "lookup=amo&lang=latin", "language=lat&word=amo"},
		{"l wins over lookup", "l=amo&lookup=amas&la=lat", "language=lat&word=amo"},
		{"empty l falls back", "l=&lookup=amo&la=lat", "language=lat&word=amo"},
		{"la wins over lang", "l=amo&la=lat&lang=greek", "language=lat&word=amo"},
		{"language case", "l=amo&la=LATIN", "language=lat&word=amo"},
		{"first value wins", "l=amo&l=amas&la=lat", "language=lat&word=amo"},
		{"no word", "la=greek", ""},
		{"empty", "", ""},
		{"no data for arabic", "l=ktb&la=ar", ""},
		{"document via sheet", "l=mh=nin&d=Perseus:text:1999.01.0133:book=1", "document_id=tlg0012.tlg001.perseus-grc1&language=grc&word=mh%3Dnin"},
		{"encoded document", "l=mh=nin&d=Perseus%3Atext%3A1999.01.0134", "document_id=tlg0012.tlg001.perseus-eng4&language=grc&word=mh%3Dnin"},
		{"cts document", "l=mh=nin&d=urn:cts:greekLit:tlg0012.tlg001.perseus-grc3:1.1", "document_id=tlg0012.tlg001.perseus-grc2&language=grc&word=mh%3Dnin"},
		{"unknown document dropped", "l=mh=nin&d=Perseus:text:1999.04.0057", "language=grc&word=mh%3Dnin"},
		{"prior with i", "l=ou%29k&prior=ei%29%3D&i=3&d=Perseus:text:1999.01.0133", "document_id=tlg0012.tlg001.perseus-grc1&language=grc&prior_word=ei%29%3D&word=ou%29k"},
		{"prior without i ignored", "l=ou%29k&prior=ei%29%3D", "language=grc&word=ou%29k"},
		{"prior with bad i ignored", "l=ou%29k&prior=ei%29%3D&i=x", "language=grc&word=ou%29k"},
		{"can dropped", "l=ou%29k&can=ou%29k0&i=1", "language=grc&word=ou%29k"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ""
			if q := MorphQuery(c.query, idx, mp); q != nil {
				got = q.Encode()
			}
			if got != c.want {
				t.Errorf("MorphQuery(%q) = %q; want %q", c.query, got, c.want)
			}
		})
	}
}

func TestServeMorph(t *testing.T) {
	s := newTestServer(t, true)
	s.Limiter = nil
	s.MorphURL = "https://www.perseus.tufts.edu/morph"
	for target, want := range map[string]string{
		"/hopper/morph?l=lo/gos&la=greek":    "https://www.perseus.tufts.edu/morph?language=grc&word=lo%2Fgos",
		"/cgi-bin/morph?lookup=amo&lang=lat": "https://www.perseus.tufts.edu/morph?language=lat&word=amo",
		"/hopper/morph":                      "https://www.perseus.tufts.edu/morph",
	} {
		w := get(s, target)
		if w.Code != http.StatusFound || w.Header().Get("Location") != want {
			t.Errorf("GET %s = %d %q; want 302 %q", target, w.Code, w.Header().Get("Location"), want)
		}
	}
	// The new page's own URL reaching this server must not redirect to itself.
	for _, target := range []string{"/morph", "/morph/", "/morph?word=lo/gos&language=grc"} {
		r := httptest.NewRequest(http.MethodGet, "http://www.perseus.tufts.edu"+target, nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s on the morph host = %d; want 404", target, w.Code)
		}
	}
	// ...but the legacy /morph on another host redirects.
	if w := get(s, "/morph?l=lo/gos"); w.Code != http.StatusFound {
		t.Errorf("legacy /morph on another host = %d", w.Code)
	}
}
