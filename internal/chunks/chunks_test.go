package chunks

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const urn = "urn:cts:greekLit:tlg0003.tlg001.perseus-grc2"

func TestPassages(t *testing.T) {
	var hits atomic.Int32
	var mu sync.Mutex
	status, body := http.StatusOK, `["1.1.1", "1.1.2", "bad passage", "../x", "2.1.1"]`
	mvp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/"+urn+"/chunks.json" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer mvp.Close()
	c := &Cache{Base: mvp.URL, TTL: 50 * time.Millisecond, FailTTL: time.Hour}

	// Concurrent first requests share one fetch.
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, ok := c.Passages(context.Background(), urn)
			if !ok || len(got) != 3 || got[2] != "2.1.1" {
				t.Errorf("Passages = %v %v; want the 3 safe passages", got, ok)
			}
		}()
	}
	wg.Wait()
	if n := hits.Load(); n != 1 {
		t.Errorf("%d fetches; want 1", n)
	}

	// After the TTL a failing refetch keeps the old list.
	mu.Lock()
	status, body = http.StatusInternalServerError, ""
	mu.Unlock()
	time.Sleep(60 * time.Millisecond)
	if got, ok := c.Passages(context.Background(), urn); !ok || len(got) != 3 {
		t.Errorf("stale Passages = %v %v", got, ok)
	}
	time.Sleep(20 * time.Millisecond) // let the background refetch fail
	if got, ok := c.Passages(context.Background(), urn); !ok || len(got) != 3 {
		t.Errorf("after failed refetch Passages = %v %v", got, ok)
	}

	// A version that was never fetched successfully reports false, and the
	// failure is remembered.
	before := hits.Load()
	for range 3 {
		if _, ok := c.Passages(context.Background(), "urn:cts:greekLit:tlg9999.tlg001.perseus-grc1"); ok {
			t.Error("missing chunks.json reported ok")
		}
	}
	if n := hits.Load() - before; n != 1 {
		t.Errorf("%d fetches for a missing version; want 1", n)
	}
}

func TestPassagesTimeout(t *testing.T) {
	release := make(chan struct{})
	mvp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer mvp.Close()
	defer close(release)
	c := &Cache{Base: mvp.URL, Timeout: 50 * time.Millisecond}
	start := time.Now()
	if _, ok := c.Passages(context.Background(), urn); ok {
		t.Error("hung fetch reported ok")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("waited %s", d)
	}
}
