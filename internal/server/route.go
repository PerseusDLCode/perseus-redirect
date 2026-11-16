package server

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/PerseusDLCode/perseus-redirect/internal/manifest"
	"github.com/PerseusDLCode/perseus-redirect/internal/mapping"
	"github.com/PerseusDLCode/perseus-redirect/internal/resolve"
)

// Category is the routing decision for a request, before any HTTP is written.
type Category string

const (
	CatRedirect    Category = "redirect"    // resolved reading view
	CatUnresolved  Category = "unresolved"  // reading view we couldn't place (404 "moved" page)
	CatHome        Category = "home"        // / or /hopper -> MVP home
	CatCollections Category = "collections" // /hopper/collection -> MVP /collections/
	CatMorph       Category = "morph"       // morph.jsp -> the new morph page
	CatGone        Category = "gone"        // hopper tools that no longer exist (410)
	CatNotFound    Category = "not-found"   // anything else (404)
)

// Decision is what to do with a request; Route computes it without I/O.
type Decision struct {
	Category Category
	ID       resolve.Identifier
	Result   resolve.Result
	Query    url.Values // CatMorph: the new morph page's query (nil: bare lookup form)
}

// readingViews are the legacy endpoints that displayed a text. Matched on the
// last path segment (".jsp" stripped), because crawlers following relative
// links also produce /citations/text, /people/text, /texts/text and so on.
var readingViews = map[string]bool{
	"text": true, "ptext": true, "xmlchunk": true, "xmltoc": true,
	"cts": true, "query": true, "citequery": true, "citequery3": true,
}

var (
	slashes   = regexp.MustCompile(`/{2,}`)
	absPrefix = regexp.MustCompile(`(?i)^/*https?:/+[^/]*`)
)

// NormalizePath cleans a decoded request path for routing: a scheme and host
// glued onto the path, stray spaces ("/hopper%20/text") and repeated slashes
// all go. The result is lower-cased.
func NormalizePath(p string) string {
	p = absPrefix.ReplaceAllString(p, "")
	p = strings.ReplaceAll(p, " ", "")
	p = slashes.ReplaceAllString("/"+p, "/")
	return strings.ToLower(p)
}

// Route classifies a request. idx may be nil (no manifest loaded yet), in
// which case reading views come back unresolved with an empty Result; the
// server answers those with 503 instead.
func Route(path, rawQuery string, idx *manifest.Index, mp *mapping.Mapping) Decision {
	np := NormalizePath(path)
	id := resolve.Extract(path, rawQuery)
	segs := strings.FieldsFunc(np, func(r rune) bool { return r == '/' })
	last := ""
	if len(segs) > 0 {
		last = strings.TrimSuffix(segs[len(segs)-1], ".jsp")
	}

	reading := readingViews[last] || strings.Contains(np, "urn:cts:") || strings.Contains(np, "perseus:")
	switch {
	// Before reading views: a morph link's d= names a text, but the reader
	// wanted the word. Matched on the last segment like reading views
	// (/hopper/morph, /cgi-bin/morph, /texts/morph, /hopper/morph.jsp, ...).
	case last == "morph":
		return Decision{Category: CatMorph, Query: MorphQuery(rawQuery, idx, mp)}
	case reading:
		if id.Kind == resolve.KindNone {
			return Decision{Category: CatUnresolved, Result: resolve.Result{Outcome: resolve.NoIdentifier}}
		}
		if idx == nil {
			return Decision{Category: CatUnresolved, ID: id}
		}
		res := resolve.Resolve(id, idx, mp)
		if res.Resolved() {
			return Decision{Category: CatRedirect, ID: id, Result: res}
		}
		return Decision{Category: CatUnresolved, ID: id, Result: res}
	case len(segs) == 0 || (len(segs) == 1 && (last == "hopper" || last == "index" || last == "index.html")) ||
		(len(segs) == 2 && segs[0] == "hopper" && (last == "index" || last == "home")):
		return Decision{Category: CatHome}
	case last == "collection" || last == "collections":
		return Decision{Category: CatCollections}
	case segs[0] == "hopper" || segs[0] == "cgi-bin":
		return Decision{Category: CatGone}
	}
	return Decision{Category: CatNotFound}
}
