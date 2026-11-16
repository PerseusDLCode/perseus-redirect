package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/PerseusDLCode/perseus-redirect/internal/manifest"
	"github.com/PerseusDLCode/perseus-redirect/internal/testdata"
)

func newTestServer(t *testing.T, loaded bool) *Server {
	t.Helper()
	_, mp := testdata.Load(t)
	mvp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, testdata.ManifestJSON)
	}))
	t.Cleanup(mvp.Close)
	loader := &manifest.Loader{URL: mvp.URL, MinRatio: 0.9}
	if loaded {
		if err := loader.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	return &Server{
		Origin:         "https://mvp.example",
		RedirectStatus: http.StatusFound,
		Loader:         loader,
		Mapping:        mp,
		Limiter:        &RateLimiter{Rate: 1, Burst: 3, MaxIPs: 10},
		Stats:          NewStats(),
	}
}

func get(s *Server, target string, mutate ...func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for _, m := range mutate {
		m(r)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestServeHTTP(t *testing.T) {
	s := newTestServer(t, true)
	s.Limiter = nil
	cases := []struct {
		target   string
		status   int
		location string
	}{
		{"/hopper/text?doc=Perseus:text:1999.01.0133:book=1", 302, "https://mvp.example/iliad-grc1/"},
		{"/hopper/text?doc=Perseus:text:1999.04.0057:alphabetic", 404, ""},
		{"/hopper/nebrowser?doc=Perseus:text:1999.01.0133", 410, ""},
		{"/", 302, "https://mvp.example/"},
		{"/hopper/collection?collection=x", 302, "https://mvp.example/collections/"},
		{"/nope", 404, ""},
		{"/healthz", 200, ""},
		{"/robots.txt", 200, ""},
	}
	for _, c := range cases {
		w := get(s, c.target)
		if w.Code != c.status || w.Header().Get("Location") != c.location {
			t.Errorf("GET %s = %d %q; want %d %q", c.target, w.Code, w.Header().Get("Location"), c.status, c.location)
		}
	}
	r := httptest.NewRequest(http.MethodPost, "/hopper/text", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d", w.Code)
	}
	totals, _ := s.Stats.Totals()
	if totals["exact"] != 1 || totals["unresolved"] != 1 || totals["gone"] != 1 {
		t.Errorf("totals = %v", totals)
	}
	if line := s.Stats.Flush(5); !strings.Contains(line, "Perseus:text:1999.04.0057:alphabetic (1)") {
		t.Errorf("flush = %q", line)
	}
}

func TestPageEscapes(t *testing.T) {
	s := newTestServer(t, true)
	s.Origin = `https://x"><script>`
	w := get(s, "/nope")
	if strings.Contains(w.Body.String(), "<script>") {
		t.Error("origin not escaped")
	}
}

func TestNoManifestYet(t *testing.T) {
	s := newTestServer(t, false)
	if w := get(s, "/hopper/text?doc=Perseus:text:1999.01.0133"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("reading view = %d, want 503", w.Code)
	}
	if w := get(s, "/healthz"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("healthz = %d, want 503", w.Code)
	}
	if w := get(s, "/"); w.Code != http.StatusFound {
		t.Errorf("home = %d, want 302", w.Code)
	}
}

func TestRateLimit(t *testing.T) {
	s := newTestServer(t, true)
	for i := range 3 {
		if w := get(s, "/"); w.Code != http.StatusFound {
			t.Fatalf("request %d = %d", i, w.Code)
		}
	}
	if w := get(s, "/"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("4th request = %d, want 429", w.Code)
	}
	// Another client is unaffected.
	other := func(r *http.Request) { r.RemoteAddr = "192.0.2.99:1234" }
	if w := get(s, "/", other); w.Code != http.StatusFound {
		t.Fatalf("other client = %d", w.Code)
	}
	// Health checks are never limited.
	if w := get(s, "/healthz"); w.Code != http.StatusOK {
		t.Fatalf("healthz = %d", w.Code)
	}
}

func TestRateLimiterRefillsAndBounds(t *testing.T) {
	l := &RateLimiter{Rate: 1, Burst: 1, MaxIPs: 2}
	a := netip.MustParseAddr("192.0.2.1")
	now := time.Unix(0, 0)
	if !l.Allow(a, now) || l.Allow(a, now) {
		t.Fatal("burst of 1 not enforced")
	}
	if !l.Allow(a, now.Add(1100*time.Millisecond)) {
		t.Fatal("bucket did not refill")
	}
	for i := range 10 {
		l.Allow(netip.AddrFrom4([4]byte{198, 51, 100, byte(i)}), now)
	}
	if len(l.buckets) > 2 {
		t.Fatalf("tracking %d clients, cap is 2", len(l.buckets))
	}
}

func TestClientIP(t *testing.T) {
	lb := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	req := func(remote string, xff ...string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		for _, x := range xff {
			r.Header.Add("X-Forwarded-For", x)
		}
		return r
	}
	cases := []struct {
		r    *http.Request
		want string
	}{
		{req("203.0.113.5:1"), "203.0.113.5"},
		{req("203.0.113.5:1", "1.2.3.4"), "203.0.113.5"},      // untrusted peer: header ignored
		{req("10.1.1.1:1", "1.2.3.4"), "1.2.3.4"},             // via the LB
		{req("10.1.1.1:1", "6.6.6.6, 1.2.3.4"), "1.2.3.4"},    // spoofed leftmost entry ignored
		{req("10.1.1.1:1", "1.2.3.4", "10.2.2.2"), "1.2.3.4"}, // trusted hops skipped
		{req("[::ffff:203.0.113.5]:1"), "203.0.113.5"},        // v4-mapped
		{req("10.1.1.1:1", "garbage"), "10.1.1.1"},            // unparsable header
	}
	for _, c := range cases {
		if got := ClientIP(c.r, lb); got.String() != c.want {
			t.Errorf("ClientIP(%s, %v) = %s; want %s", c.r.RemoteAddr, c.r.Header.Values("X-Forwarded-For"), got, c.want)
		}
	}
}

func TestLimitListener(t *testing.T) {
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := LimitListener(inner, 1)
	defer ln.Close()
	accepted := make(chan net.Conn, 2)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- c
		}
	}()
	c1, _ := net.Dial("tcp", inner.Addr().String())
	defer c1.Close()
	c2, _ := net.Dial("tcp", inner.Addr().String())
	defer c2.Close()
	first := <-accepted
	select {
	case <-accepted:
		t.Fatal("second connection accepted past the cap")
	case <-time.After(100 * time.Millisecond):
	}
	first.Close()
	select {
	case c := <-accepted:
		c.Close()
	case <-time.After(time.Second):
		t.Fatal("second connection not accepted after the first closed")
	}
}

func TestNormalizePath(t *testing.T) {
	for in, want := range map[string]string{
		"/hopper//text":                          "/hopper/text",
		"/hopper /text":                          "/hopper/text",
		"/Hopper/Text.jsp":                       "/hopper/text.jsp",
		"/http:/www.perseus.tufts.edu/hopper/x":  "/hopper/x",
		"https://www.perseus.tufts.edu/hopper/x": "/hopper/x",
		"":                                       "/",
	} {
		if got := NormalizePath(in); got != want {
			t.Errorf("NormalizePath(%q) = %q; want %q", in, got, want)
		}
	}
}
