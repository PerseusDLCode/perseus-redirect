// Package chunks fetches and caches each MVP version's chunk boundaries
// (/urn:cts:<version>/chunks.json: the passage of every page, in reading
// order), so a cited passage can be mapped to the page that contains it.
//
// It is fetched lazily, the first time a link cites a passage in that
// version, instead of with the manifest: the whole corpus has a few hundred
// thousand chunks, and most versions are never cited. Anything that goes
// wrong just means the reader lands on the first page.
package chunks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// maxBytes bounds one chunks.json. The largest real one is well under 1 MB.
const maxBytes = 16 << 20

// Cache maps version URNs to their chunk passages.
type Cache struct {
	Base          string        // MVP origin (or internal address) chunks.json is fetched from, no trailing slash
	Client        *http.Client  // defaults to a client with Timeout
	Timeout       time.Duration // per fetch, including waiting for a fetch slot (default 3s)
	TTL           time.Duration // how long a fetched list is used before it is refetched (default 1h)
	FailTTL       time.Duration // how long a failed fetch is remembered (default 1m)
	MaxConcurrent int           // concurrent fetches (default 8)
	MaxEntries    int           // versions cached; past this the cache is emptied (default 20000)
	Logger        *log.Logger

	once    sync.Once
	sem     chan struct{}
	mu      sync.Mutex
	entries map[string]*entry
}

type entry struct {
	ready    chan struct{} // closed when the first fetch finishes
	passages []string      // nil until a fetch succeeds
	expires  time.Time
	fetching bool
}

func (c *Cache) init() {
	c.once.Do(func() {
		if c.Timeout <= 0 {
			c.Timeout = 3 * time.Second
		}
		if c.TTL <= 0 {
			c.TTL = time.Hour
		}
		if c.FailTTL <= 0 {
			c.FailTTL = time.Minute
		}
		if c.MaxConcurrent <= 0 {
			c.MaxConcurrent = 8
		}
		if c.MaxEntries <= 0 {
			c.MaxEntries = 20000
		}
		if c.Client == nil {
			c.Client = &http.Client{Timeout: c.Timeout}
		}
		c.sem = make(chan struct{}, c.MaxConcurrent)
		c.entries = map[string]*entry{}
	})
}

// Passages returns a version's chunk passages. The first request for a
// version waits (up to Timeout, or until ctx ends) for the fetch; later ones
// are served from memory, and an expired list keeps being served while it is
// refetched in the background. Concurrent requests share one fetch.
func (c *Cache) Passages(ctx context.Context, versionURN string) ([]string, bool) {
	c.init()
	key := strings.ToLower(versionURN)
	now := time.Now()

	c.mu.Lock()
	e := c.entries[key]
	if e == nil {
		if len(c.entries) >= c.MaxEntries {
			c.entries = map[string]*entry{}
		}
		e = &entry{ready: make(chan struct{})}
		c.entries[key] = e
	}
	if !e.fetching && (e.expires.IsZero() || now.After(e.expires)) {
		e.fetching = true
		go c.fetch(e, versionURN)
	}
	passages := e.passages
	c.mu.Unlock()

	if passages != nil {
		return passages, len(passages) > 0
	}
	select {
	case <-e.ready:
	case <-ctx.Done():
		return nil, false
	}
	c.mu.Lock()
	passages = e.passages
	c.mu.Unlock()
	return passages, len(passages) > 0
}

func (c *Cache) fetch(e *entry, versionURN string) {
	ctx, cancel := context.WithTimeout(context.Background(), c.Timeout)
	defer cancel()
	passages, err := c.get(ctx, versionURN)

	c.mu.Lock()
	now := time.Now()
	if err != nil {
		// Keep serving a list fetched earlier; MVP being briefly unreachable
		// doesn't change where its pages are.
		e.expires = now.Add(c.FailTTL)
	} else {
		e.passages, e.expires = passages, now.Add(c.TTL)
	}
	e.fetching = false
	select {
	case <-e.ready:
	default:
		close(e.ready)
	}
	c.mu.Unlock()
	if err != nil && c.Logger != nil {
		c.Logger.Printf("chunks: %s: %v", versionURN, err)
	}
}

func (c *Cache) get(ctx context.Context, versionURN string) ([]string, error) {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for a fetch slot: %w", ctx.Err())
	}
	u := c.Base + "/" + url.PathEscape(versionURN) + "/chunks.json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "perseus-redirect")
	resp, err := c.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", u, resp.StatusCode)
	}
	var raw []string
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBytes)).Decode(&raw); err != nil {
		return nil, fmt.Errorf("GET %s: %w", u, err)
	}
	passages := make([]string, 0, len(raw))
	for _, p := range raw {
		if safePassage.MatchString(p) {
			passages = append(passages, p)
		}
	}
	return passages, nil
}

// safePassage is what a chunk passage may contain to be put in a redirect
// URL as is. Real ones are like "1.1", "12a", "1-48", "pr.1"; anything else
// is dropped, so a link citing it lands on the first page.
var safePassage = regexp.MustCompile(`^[A-Za-z0-9._\-]{1,100}$`)
