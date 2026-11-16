package manifest_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PerseusDLCode/perseus-redirect/internal/manifest"
	"github.com/PerseusDLCode/perseus-redirect/internal/testdata"
)

func TestParseRejects(t *testing.T) {
	for name, body := range map[string]string{
		"bad json":       `{`,
		"wrong schema":   `{"schema_version": 2, "versions": {"urn:cts:a:b.c.d": {"href": "/x/"}}}`,
		"empty":          `{"schema_version": 1, "versions": {}}`,
		"absolute href":  `{"schema_version": 1, "versions": {"urn:cts:a:b.c.d": {"href": "https://evil.example/"}}}`,
		"protocol-rel":   `{"schema_version": 1, "versions": {"urn:cts:a:b.c.d": {"href": "//evil.example/"}}}`,
		"backslash":      `{"schema_version": 1, "versions": {"urn:cts:a:b.c.d": {"href": "/\\evil.example/"}}}`,
		"header inject":  `{"schema_version": 1, "versions": {"urn:cts:a:b.c.d": {"href": "/x\r\nSet-Cookie: a"}}}`,
		"dangling fam":   `{"schema_version": 1, "versions": {"urn:cts:a:b.c.d": {"href": "/x/"}}, "families": {"urn:cts:a:b.c.e": "urn:cts:a:b.c.e1"}}`,
		"dangling works": `{"schema_version": 1, "versions": {"urn:cts:a:b.c.d": {"href": "/x/"}}, "works": {"urn:cts:a:b.c": ["urn:cts:a:b.c.zz"]}}`,
	} {
		if _, err := manifest.Parse([]byte(body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := manifest.Parse([]byte(testdata.ManifestJSON)); err != nil {
		t.Errorf("fixture rejected: %v", err)
	}
}

// fakeMVP serves a manifest whose body can be swapped, honouring ETags.
type fakeMVP struct {
	mu       sync.Mutex
	body     string
	status   int
	requests int
	cond     int // conditional requests answered 304
}

func (f *fakeMVP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	etag := fmt.Sprintf(`"%d"`, len(f.body))
	if r.Header.Get("If-None-Match") == etag {
		f.cond++
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("ETag", etag)
	_, _ = w.Write([]byte(f.body))
}

func (f *fakeMVP) set(body string, status int) {
	f.mu.Lock()
	f.body, f.status = body, status
	f.mu.Unlock()
}

func manifestWith(n int) string {
	m := manifest.Manifest{SchemaVersion: 1, Versions: map[string]manifest.Version{}}
	for i := range n {
		m.Versions[fmt.Sprintf("urn:cts:greekLit:tlg%04d.tlg001.perseus-grc1", i)] = manifest.Version{Href: fmt.Sprintf("/t%d/", i)}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func TestLoader(t *testing.T) {
	mvp := &fakeMVP{body: manifestWith(100)}
	srv := httptest.NewServer(mvp)
	defer srv.Close()
	cache := filepath.Join(t.TempDir(), "cts-urns.json")
	l := &manifest.Loader{URL: srv.URL, CachePath: cache, MinRatio: 0.9, Grace: time.Hour}
	ctx := context.Background()

	if err := l.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if l.Current().Count != 100 {
		t.Fatalf("count = %d", l.Current().Count)
	}
	if b, err := os.ReadFile(cache); err != nil || !strings.Contains(string(b), "tlg0099") {
		t.Fatalf("cache not written: %v", err)
	}

	// Unchanged: conditional request, nothing swapped.
	if err := l.Refresh(ctx); err != nil || mvp.cond != 1 {
		t.Fatalf("conditional refresh: err=%v cond=%d", err, mvp.cond)
	}

	// Broken deploys keep the old manifest.
	for name, set := range map[string]func(){
		"500":     func() { mvp.set("", 500) },
		"garbage": func() { mvp.set("<html>", 0) },
		"shrunk":  func() { mvp.set(manifestWith(50), 0) },
	} {
		set()
		if err := l.Refresh(ctx); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if l.Current().Count != 100 {
			t.Errorf("%s: count = %d, want 100 kept", name, l.Current().Count)
		}
		if l.Status().LastError == "" {
			t.Errorf("%s: no error recorded", name)
		}
	}

	// Growth is fine.
	mvp.set(manifestWith(120), 0)
	if err := l.Refresh(ctx); err != nil || l.Current().Count != 120 {
		t.Fatalf("growth: err=%v count=%d", err, l.Current().Count)
	}

	// A restart during an MVP outage serves from cache.
	mvp.set("", 503)
	l2 := &manifest.Loader{URL: srv.URL, CachePath: cache, MinRatio: 0.9}
	if err := l2.LoadCache(); err != nil {
		t.Fatal(err)
	}
	if err := l2.Refresh(ctx); err == nil {
		t.Fatal("refresh during outage succeeded")
	}
	if l2.Current() == nil || l2.Current().Count != 120 || l2.Status().Source != "cache" {
		t.Fatalf("cache fallback: %+v", l2.Status())
	}
}

func TestLoaderAcceptsPersistentShrink(t *testing.T) {
	mvp := &fakeMVP{body: manifestWith(100)}
	srv := httptest.NewServer(mvp)
	defer srv.Close()
	l := &manifest.Loader{URL: srv.URL, MinRatio: 0.9, Grace: 50 * time.Millisecond}
	ctx := context.Background()
	if err := l.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	mvp.set(manifestWith(10), 0)
	if err := l.Refresh(ctx); err == nil {
		t.Fatal("shrink accepted immediately")
	}
	time.Sleep(60 * time.Millisecond)
	if err := l.Refresh(ctx); err != nil || l.Current().Count != 10 {
		t.Fatalf("persistent shrink: err=%v count=%d", err, l.Current().Count)
	}
}

func TestIndexIsCaseInsensitive(t *testing.T) {
	idx, err := manifest.Parse([]byte(testdata.ManifestJSON))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := idx.Version("URN:CTS:GREEKLIT:TLG0012.TLG001.PERSEUS-GRC2"); !ok {
		t.Error("version lookup is case-sensitive")
	}
	if _, v, ok := idx.Family("urn:cts:greeklit:tlg0012.tlg001.perseus-eng"); !ok || v.Href != "/iliad-eng4/" {
		t.Error("family lookup failed")
	}
}
