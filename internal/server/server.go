// Package server is the HTTP front of the redirect service.
package server

import (
	"context"
	"encoding/json"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/PerseusDLCode/perseus-redirect/internal/manifest"
	"github.com/PerseusDLCode/perseus-redirect/internal/mapping"
	"github.com/PerseusDLCode/perseus-redirect/internal/resolve"
)

// PassageSource returns a version's chunk passages in reading order
// (chunks.Cache), reporting false if they aren't available.
type PassageSource interface {
	Passages(ctx context.Context, versionURN string) ([]string, bool)
}

// Server answers legacy Perseus URLs.
type Server struct {
	Origin         string // MVP origin, no trailing slash: "https://perseus.tufts.edu"
	MorphURL       string // the new morph page, absolute: "https://perseus.tufts.edu/morph"
	RedirectStatus int    // 302 until coverage is trusted, then 301
	Loader         *manifest.Loader
	Mapping        *mapping.Mapping
	Chunks         PassageSource // nil: always land on a version's first page
	Limiter        *RateLimiter
	TrustedProxies []netip.Prefix
	Stats          *Stats
	LogRequests    bool
	Logger         *log.Logger
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch r.URL.Path {
	case "/healthz":
		s.health(w)
		return
	case "/robots.txt":
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write([]byte(robotsTxt))
		return
	}

	if !s.Limiter.Allow(ClientIP(r, s.TrustedProxies), time.Now()) {
		s.Stats.Record("rate-limited", "")
		h.Set("Retry-After", "10")
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}

	idx := s.Loader.Current()
	d := Route(r.URL.Path, r.URL.RawQuery, idx, s.Mapping)
	label := string(d.Category)
	if d.Result.Outcome != "" {
		label = string(d.Result.Outcome)
	}
	href := d.Result.Href
	if d.Category == CatRedirect && d.Result.Passage != "" {
		var ok bool
		if href, ok = s.passageHref(r.Context(), d.Result); ok {
			label += "+passage"
		} else {
			label += "+first-page"
		}
	}
	if s.LogRequests {
		s.Logger.Printf("%s %q -> %s %s", r.Method, r.URL.RequestURI(), label, href)
	}

	switch d.Category {
	case CatRedirect:
		s.Stats.Record(label, "")
		s.redirect(w, r, href)
	case CatHome:
		s.Stats.Record(label, "")
		s.redirect(w, r, "/")
	case CatCollections:
		s.Stats.Record(label, "")
		s.redirect(w, r, "/collections/")
	case CatMorph:
		if s.isMorphPage(r) {
			// The load balancer sent the new morph page's own URL here: a
			// redirect would loop.
			s.Stats.Record("morph-loop", "")
			s.page(w, http.StatusNotFound, "Page not found", "The Perseus Digital Library has moved to a new site.")
			return
		}
		s.Stats.Record(label, "")
		target := s.MorphURL
		if d.Query != nil {
			target += "?" + d.Query.Encode()
		}
		s.redirectTo(w, target)
	case CatUnresolved:
		if idx == nil && d.ID.Kind != resolve.KindNone {
			s.Stats.Record("no-manifest", "")
			h.Set("Retry-After", "60")
			s.page(w, http.StatusServiceUnavailable, "Perseus is moving",
				"This text will be available again shortly. Please try again in a minute.")
			return
		}
		s.Stats.Record(label, d.ID.String())
		s.page(w, http.StatusNotFound, "Perseus has moved",
			"The Perseus Digital Library has moved to a new site, but we couldn't find the text this link points to there.")
	case CatGone:
		s.Stats.Record(label, "")
		s.page(w, http.StatusGone, "Perseus has moved",
			"The Perseus Digital Library has moved to a new site. This page of the old site no longer exists.")
	default:
		s.Stats.Record(label, "")
		s.page(w, http.StatusNotFound, "Page not found",
			"The Perseus Digital Library has moved to a new site.")
	}
}

// passageHref returns the page of res's version that holds the cited passage,
// or the version's first page (and false) when the passage can't be placed.
func (s *Server) passageHref(ctx context.Context, res resolve.Result) (string, bool) {
	if s.Chunks == nil {
		return res.Href, false
	}
	passages, ok := s.Chunks.Passages(ctx, res.URN)
	if !ok {
		return res.Href, false
	}
	chunk, ok := resolve.FindChunk(passages, res.Passage)
	if !ok {
		return res.Href, false
	}
	href := "/" + res.URN + ":" + chunk + "/"
	if manifest.CheckHref(href) != nil {
		return res.Href, false
	}
	return href, true
}

func (s *Server) redirect(w http.ResponseWriter, r *http.Request, href string) {
	s.redirectTo(w, s.Origin+href)
}

func (s *Server) redirectTo(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	// Bounded caching even for 301s, which browsers otherwise keep forever.
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.WriteHeader(s.RedirectStatus)
}

var pageTmpl = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title>{{.Title}}</title>
<style>
body{font:18px/1.5 Georgia,serif;max-width:36em;margin:3em auto;padding:0 1em;color:#222;background:#fff}
a{color:#7a2a12}
@media (prefers-color-scheme:dark){body{color:#ddd;background:#181818}a{color:#e8a07f}}
</style></head><body>
<h1>{{.Title}}</h1>
<p>{{.Message}}</p>
<p><a href="{{.Origin}}/collections/">Browse the collections</a> or <a href="{{.Origin}}/search/">search the library</a>.</p>
</body></html>
`))

func (s *Server) page(w http.ResponseWriter, status int, title, message string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	if status != http.StatusServiceUnavailable {
		h.Set("Cache-Control", "public, max-age=3600")
	}
	w.WriteHeader(status)
	_ = pageTmpl.Execute(w, struct{ Title, Message, Origin string }{title, message, s.Origin})
}

func (s *Server) health(w http.ResponseWriter) {
	totals, started := s.Stats.Totals()
	ms := s.Loader.Status()
	body := map[string]any{
		"ok":       s.Loader.Current() != nil,
		"manifest": ms,
		"mapping": map[string]any{
			"rows":     len(s.Mapping.Rows),
			"problems": len(s.Mapping.Problems),
		},
		"requests_since": started.UTC(),
		"requests":       totals,
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	if s.Loader.Current() == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(body)
}

// Crawlers may follow reading-view redirects (that's how their indexes move
// to the new site); the old tools behind them are gone.
var robotsTxt = strings.Join([]string{
	"User-agent: *",
	"Allow: /hopper/text",
	"Allow: /hopper/xmlchunk",
	"Allow: /hopper/xmltoc",
	"Allow: /texts/",
	"Allow: /citations/",
	"Allow: /cgi-bin/ptext",
	"Allow: /cgi-bin/text",
	"Disallow: /hopper/",
	"Disallow: /cgi-bin/",
	"",
}, "\n")

// isMorphPage reports whether r is for the morph page this server redirects
// morph links to, i.e. whether redirecting would send the client back here.
func (s *Server) isMorphPage(r *http.Request) bool {
	u, err := url.Parse(s.MorphURL)
	if err != nil {
		return false
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.EqualFold(host, u.Hostname()) &&
		strings.TrimSuffix(NormalizePath(r.URL.Path), "/") == strings.TrimSuffix(strings.ToLower(u.Path), "/")
}
