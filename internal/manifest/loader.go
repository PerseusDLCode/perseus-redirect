package manifest

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// maxManifestBytes bounds how much of a response is read. The real manifest
// is a few MB; anything near this is a misconfigured MANIFEST_URL.
const maxManifestBytes = 256 << 20

// Loader keeps the current manifest index, refreshing it from MVP and falling
// back to the last good copy on disk.
type Loader struct {
	URL       string
	CachePath string        // last good manifest; "" disables the disk cache
	Client    *http.Client  // defaults to a client with a 60s timeout
	MinRatio  float64       // reject a manifest with fewer versions than this share of the current one
	Grace     time.Duration // ...unless the same smaller manifest has been served for this long
	Logger    *log.Logger

	cur atomic.Pointer[Index]

	mu         sync.Mutex
	etag       string
	lastMod    string
	status     Status
	shrinkHash [32]byte
	shrinkSeen time.Time
}

// Status is what /healthz reports about the manifest.
type Status struct {
	Versions    int       `json:"versions"`
	Source      string    `json:"source"` // "remote" or "cache"
	LoadedAt    time.Time `json:"loaded_at"`
	CheckedAt   time.Time `json:"checked_at"`
	LastError   string    `json:"last_error,omitempty"`
	LastErrorAt time.Time `json:"last_error_at,omitzero"`
}

// Current returns the manifest in use, or nil if none has loaded yet.
func (l *Loader) Current() *Index { return l.cur.Load() }

// Status returns a snapshot of the loader's state.
func (l *Loader) Status() Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.status
}

func (l *Loader) logf(format string, args ...any) {
	if l.Logger != nil {
		l.Logger.Printf(format, args...)
	}
}

func (l *Loader) fail(err error) error {
	l.mu.Lock()
	l.status.LastError = err.Error()
	l.status.LastErrorAt = time.Now()
	l.mu.Unlock()
	l.logf("manifest: %v", err)
	return err
}

// LoadCache installs the on-disk copy, if there is one and nothing is loaded.
func (l *Loader) LoadCache() error {
	if l.CachePath == "" {
		return errors.New("no cache path configured")
	}
	b, err := os.ReadFile(l.CachePath)
	if err != nil {
		return err
	}
	idx, err := Parse(b)
	if err != nil {
		return fmt.Errorf("cached manifest %s: %w", l.CachePath, err)
	}
	if l.cur.CompareAndSwap(nil, idx) {
		l.mu.Lock()
		l.status.Versions, l.status.Source, l.status.LoadedAt = idx.Count, "cache", time.Now()
		l.mu.Unlock()
		l.logf("manifest: loaded %d versions from cache %s", idx.Count, l.CachePath)
	}
	return nil
}

// Refresh fetches the manifest and swaps it in if it is new and valid. On any
// failure the current manifest stays in place.
func (l *Loader) Refresh(ctx context.Context) error {
	client := l.Client
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.URL, nil)
	if err != nil {
		return l.fail(err)
	}
	req.Header.Set("User-Agent", "perseus-redirect")
	l.mu.Lock()
	// Conditional headers only help once something is loaded: after a start
	// from cache, a 304 would leave nothing to compare against.
	if l.cur.Load() != nil && l.status.Source == "remote" {
		if l.etag != "" {
			req.Header.Set("If-None-Match", l.etag)
		}
		if l.lastMod != "" {
			req.Header.Set("If-Modified-Since", l.lastMod)
		}
	}
	l.mu.Unlock()

	resp, err := client.Do(req)
	if err != nil {
		return l.fail(fmt.Errorf("fetch %s: %w", l.URL, err))
	}
	defer resp.Body.Close()
	now := time.Now()
	if resp.StatusCode == http.StatusNotModified {
		l.mu.Lock()
		l.status.CheckedAt = now
		l.mu.Unlock()
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return l.fail(fmt.Errorf("fetch %s: HTTP %d", l.URL, resp.StatusCode))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		return l.fail(fmt.Errorf("read %s: %w", l.URL, err))
	}
	if len(b) > maxManifestBytes {
		return l.fail(fmt.Errorf("%s is larger than %d bytes", l.URL, maxManifestBytes))
	}
	idx, err := Parse(b)
	if err != nil {
		return l.fail(fmt.Errorf("%s: %w", l.URL, err))
	}
	if err := l.checkShrink(idx, b, now); err != nil {
		return l.fail(err)
	}

	l.cur.Store(idx)
	l.mu.Lock()
	l.etag, l.lastMod = resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")
	l.status = Status{Versions: idx.Count, Source: "remote", LoadedAt: now, CheckedAt: now}
	l.mu.Unlock()
	if err := l.writeCache(b); err != nil {
		l.logf("manifest: could not write cache: %v", err)
	}
	return nil
}

// checkShrink refuses a manifest that is much smaller than the current one,
// which almost always means a broken MVP deploy rather than texts being
// withdrawn. A genuine shrink is accepted once the same smaller manifest has
// been published continuously for the grace period, so the server never gets
// stuck on an old copy forever.
func (l *Loader) checkShrink(idx *Index, b []byte, now time.Time) error {
	cur := l.cur.Load()
	if cur == nil || float64(idx.Count) >= l.MinRatio*float64(cur.Count) {
		l.mu.Lock()
		l.shrinkSeen = time.Time{}
		l.mu.Unlock()
		return nil
	}
	sum := sha256.Sum256(b)
	l.mu.Lock()
	defer l.mu.Unlock()
	if sum != l.shrinkHash || l.shrinkSeen.IsZero() {
		l.shrinkHash, l.shrinkSeen = sum, now
	}
	if now.Sub(l.shrinkSeen) >= l.Grace {
		l.logf("manifest: accepting smaller manifest (%d versions, was %d) after %s unchanged", idx.Count, cur.Count, l.Grace)
		return nil
	}
	return fmt.Errorf("rejected manifest with %d versions (currently %d); will accept it if unchanged for %s",
		idx.Count, cur.Count, l.Grace)
}

func (l *Loader) writeCache(b []byte) error {
	if l.CachePath == "" {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(l.CachePath), ".cts-urns-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), l.CachePath)
}

// Run loads the cache, then refreshes until ctx is cancelled: every
// `interval` (with jitter) once a manifest is loaded, every 30s until then.
func (l *Loader) Run(ctx context.Context, interval time.Duration) {
	if err := l.LoadCache(); err != nil && !errors.Is(err, os.ErrNotExist) {
		l.logf("manifest: %v", err)
	}
	for {
		_ = l.Refresh(ctx)
		wait := 30 * time.Second
		if l.Current() != nil {
			wait = interval + time.Duration(rand.Int64N(int64(interval/10)+1))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
