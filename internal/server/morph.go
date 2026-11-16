package server

import (
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/PerseusDLCode/perseus-redirect/internal/manifest"
	"github.com/PerseusDLCode/perseus-redirect/internal/mapping"
	"github.com/PerseusDLCode/perseus-redirect/internal/resolve"
)

// MorphQuery translates the query string of a legacy morph.jsp request
// (perseus.controllers.morph.MorphController) into the query of the new
// morph page (pdl-morph-server's web/src/routes/+page.svelte), which reads
// word, language, document_id and prior_word.
//
//	l, lookup  -> word         ("lookup" only when "l" is absent or empty)
//	la, lang   -> language     greek/grk/grc/gr -> grc, la/lat/latin -> lat, default grc
//	d          -> document_id  through the spreadsheet and manifest, as the
//	                           corpus file id the morph DB keys frequencies by
//	                           ("tlg0012.tlg001.perseus-grc2"); dropped if it
//	                           doesn't resolve
//	prior      -> prior_word   only when i is an integer, as in the old controller
//
// i (parse voting) and can (treebank) have no counterpart and are dropped,
// as are the disp.prefs cookie preferences: the new page accepts Beta Code
// and Unicode alike.
//
// It returns nil, meaning the bare lookup form, when there is no word (the
// old controller showed the empty form too) or the language is one the new
// morph server has no data for (Arabic, Old Norse, ...).
func MorphQuery(rawQuery string, idx *manifest.Index, mp *mapping.Mapping) url.Values {
	params := firstParams(rawQuery)
	word := morphForm(params["l"])
	if word == "" {
		word = morphForm(params["lookup"])
	}
	if word == "" {
		return nil
	}
	la := queryValue(params["la"])
	if la == "" {
		la = queryValue(params["lang"])
	}
	lang, ok := morphLanguage(la)
	if !ok {
		return nil
	}

	q := url.Values{"word": {word}, "language": {lang}}
	if d := queryValue(params["d"]); d != "" && idx != nil {
		if id := resolve.Classify(d); id.Kind != resolve.KindNone {
			if res := resolve.Resolve(id, idx, mp); res.Resolved() {
				q.Set("document_id", res.URN[strings.LastIndex(res.URN, ":")+1:])
			}
		}
	}
	if _, err := strconv.Atoi(queryValue(params["i"])); err == nil {
		if prior := morphForm(params["prior"]); prior != "" {
			q.Set("prior_word", prior)
		}
	}
	return q
}

// firstParams returns each parameter's first raw (undecoded) value, keyed by
// lower-cased name: like the servlet's getParameter, the first one wins.
func firstParams(rawQuery string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(rawQuery, "&") {
		k, v, _ := strings.Cut(pair, "=")
		if dk, err := url.QueryUnescape(k); err == nil {
			k = dk
		}
		k = strings.ToLower(k)
		if _, seen := out[k]; !seen && k != "" {
			out[k] = v
		}
	}
	return out
}

func queryValue(raw string) string {
	if v, err := url.QueryUnescape(raw); err == nil {
		raw = v
	}
	return strings.TrimSpace(raw)
}

// morphForm decodes a word the way MorphController did. "+" is Beta Code's
// diaeresis, not a space, so it survives decoding, and an encoded space
// ("%20") becomes "+" too. The old controller took the URL's bytes as
// ISO-8859-1 and reinterpreted them as UTF-8: here the bytes are read as
// UTF-8 directly, and a link whose bytes aren't UTF-8 is read as Latin-1.
func morphForm(raw string) string {
	if v, err := url.PathUnescape(raw); err == nil {
		raw = v
	}
	raw = fixEncoding(raw)
	return strings.ReplaceAll(strings.TrimSpace(raw), " ", "+")
}

// fixEncoding repairs the two ways old links mangle non-ASCII words: bytes
// that aren't UTF-8 at all (Latin-1, taken as is), and UTF-8 that was
// decoded as Latin-1 and re-encoded ("Î»ÏÎ³Î¿Ï" for "λόγος").
func fixEncoding(s string) string {
	if !utf8.ValidString(s) {
		r := make([]rune, len(s))
		for i := range len(s) {
			r[i] = rune(s[i])
		}
		return string(r)
	}
	b := make([]byte, 0, len(s))
	high := false
	for _, r := range s {
		if r > 0xff {
			return s
		}
		high = high || r >= 0x80
		b = append(b, byte(r))
	}
	if high && utf8.Valid(b) {
		return string(b)
	}
	return s
}

// morphLanguage maps MorphController's la values onto the new morph
// server's language codes. Only Greek and Latin have data there.
func morphLanguage(la string) (string, bool) {
	switch strings.ToLower(la) {
	case "", "greek", "grk", "grc", "gr":
		return "grc", true
	case "la", "lat", "latin":
		return "lat", true
	}
	return "", false
}
