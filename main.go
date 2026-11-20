// perseus-redirect answers legacy Perseus (hopper) URLs with a redirect to
// the matching text on MVP: the page holding the cited passage when a CTS URN
// names one, otherwise the text's first page.
//
//	perseus-redirect [serve]                  run the server (configured by environment)
//	perseus-redirect healthcheck              exit 0 if the local server is healthy (for the container)
//	perseus-redirect replay MANIFEST LOG...   replay access logs offline and report coverage
//	perseus-redirect check-mapping MANIFEST   list mapping rows that don't resolve, and data problems
//
// MANIFEST is a path or URL to cts-urns.json.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/PerseusDLCode/perseus-redirect/data"
	"github.com/PerseusDLCode/perseus-redirect/internal/chunks"
	"github.com/PerseusDLCode/perseus-redirect/internal/manifest"
	"github.com/PerseusDLCode/perseus-redirect/internal/mapping"
	"github.com/PerseusDLCode/perseus-redirect/internal/replay"
	"github.com/PerseusDLCode/perseus-redirect/internal/resolve"
	"github.com/PerseusDLCode/perseus-redirect/internal/server"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	cmd, args := "serve", os.Args[1:]
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "healthcheck":
		err = healthcheck()
	case "replay":
		err = replayCmd(args)
	case "check-mapping":
		err = checkMapping(args)
	default:
		err = fmt.Errorf("unknown command %q (want serve, healthcheck, replay or check-mapping)", cmd)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) (int, error) {
	v := env(key, "")
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return n, nil
}

func envFloat(key string, def float64) (float64, error) {
	v := env(key, "")
	if v == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return f, nil
}

func envDuration(key string, def time.Duration) (time.Duration, error) {
	v := env(key, "")
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return d, nil
}

func loadMapping() (*mapping.Mapping, error) {
	mp, err := mapping.Parse(bytes.NewReader(data.MappingCSV))
	if err != nil {
		return nil, fmt.Errorf("embedded mapping: %w", err)
	}
	return mp, nil
}

func serve() error {
	origin := strings.TrimRight(env("MVP_ORIGIN", ""), "/")
	if origin == "" {
		return errors.New("MVP_ORIGIN is required (e.g. https://perseus.tufts.edu)")
	}
	status, err := envInt("REDIRECT_STATUS", http.StatusFound)
	if err != nil {
		return err
	}
	if status != http.StatusFound && status != http.StatusMovedPermanently &&
		status != http.StatusTemporaryRedirect && status != http.StatusPermanentRedirect {
		return fmt.Errorf("REDIRECT_STATUS must be 301, 302, 307 or 308, not %d", status)
	}
	refresh, err := envDuration("REFRESH_INTERVAL", 10*time.Minute)
	if err != nil {
		return err
	}
	if refresh < time.Minute {
		return errors.New("REFRESH_INTERVAL must be at least 1m")
	}
	statsEvery, err := envDuration("STATS_INTERVAL", 15*time.Minute)
	if err != nil {
		return err
	}
	rate, err := envFloat("RATE_LIMIT", 10)
	if err != nil {
		return err
	}
	burst, err := envFloat("RATE_BURST", 60)
	if err != nil {
		return err
	}
	maxConns, err := envInt("MAX_CONNS", 1000)
	if err != nil {
		return err
	}
	var trusted []netip.Prefix
	for _, s := range strings.Split(env("TRUSTED_PROXIES", ""), ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil {
			a, aerr := netip.ParseAddr(s)
			if aerr != nil {
				return fmt.Errorf("TRUSTED_PROXIES: %q is not an address or CIDR", s)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		trusted = append(trusted, p)
	}

	mp, err := loadMapping()
	if err != nil {
		return err
	}
	log.Printf("mapping: %d rows, %d data problems (run check-mapping to list them)", len(mp.Rows), len(mp.Problems))

	logger := log.Default()
	loader := &manifest.Loader{
		URL:       env("MANIFEST_URL", origin+"/cts-urns.json"),
		CachePath: env("CACHE_PATH", "/var/lib/perseus-redirect/cts-urns.json"),
		MinRatio:  0.9,
		Grace:     24 * time.Hour,
		Logger:    logger,
	}
	chunkBase, err := siblingBase(loader.URL)
	if err != nil {
		return fmt.Errorf("MANIFEST_URL: %w", err)
	}
	morphURL := strings.TrimRight(env("MORPH_URL", origin+"/morph"), "/")
	if u, err := url.Parse(morphURL); err != nil || !u.IsAbs() || u.RawQuery != "" {
		return fmt.Errorf("MORPH_URL must be an absolute URL without a query, not %q", morphURL)
	}
	srv := &server.Server{
		Origin:         origin,
		MorphURL:       morphURL,
		RedirectStatus: status,
		Loader:         loader,
		Mapping:        mp,
		Chunks:         &chunks.Cache{Base: chunkBase, Logger: logger},
		Limiter:        &server.RateLimiter{Rate: rate, Burst: burst, MaxIPs: 100_000},
		TrustedProxies: trusted,
		Stats:          server.NewStats(),
		LogRequests:    env("LOG_REQUESTS", "") == "1",
		Logger:         logger,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go loader.Run(ctx, refresh)
	go func() {
		t := time.NewTicker(statsEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if line := srv.Stats.Flush(20); line != "" {
					log.Print(line)
				}
			}
		}
	}()

	addr := env("LISTEN", ":8080")
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	hs := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(io.Discard, "", 0), // TLS/handshake noise from scanners
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	log.Printf("listening on %s, redirecting to %s, morph to %s (HTTP %d)", addr, origin, morphURL, status)
	if err := hs.Serve(server.LimitListener(ln, maxConns)); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// siblingBase returns the directory of the manifest URL, with no trailing
// slash: version pages' chunks.json files are published beside
// cts-urns.json, so they're fetched from wherever the manifest is
// (possibly an internal address rather than MVP_ORIGIN).
func siblingBase(manifestURL string) (string, error) {
	u, err := url.Parse(manifestURL)
	if err != nil || !u.IsAbs() {
		return "", fmt.Errorf("%q is not an absolute URL", manifestURL)
	}
	dir := path.Dir(u.Path)
	if dir == "." {
		dir = ""
	}
	u.Path = strings.TrimRight(dir, "/")
	u.RawPath, u.RawQuery, u.Fragment = "", "", ""
	return u.String(), nil
}

// healthcheck lets the distroless container (no shell, no curl) check itself.
func healthcheck() error {
	port := env("LISTEN", ":8080")
	if i := strings.LastIndex(port, ":"); i >= 0 {
		port = port[i+1:]
	}
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz: HTTP %d", resp.StatusCode)
	}
	return nil
}

func readManifest(src string) (*manifest.Index, error) {
	var b []byte
	var err error
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		c := &http.Client{Timeout: 60 * time.Second}
		resp, gerr := c.Get(src)
		if gerr != nil {
			return nil, gerr
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: HTTP %d", src, resp.StatusCode)
		}
		b, err = io.ReadAll(resp.Body)
	} else {
		b, err = os.ReadFile(src)
	}
	if err != nil {
		return nil, err
	}
	return manifest.Parse(b)
}

func replayCmd(args []string) error {
	if len(args) < 2 {
		return errors.New("usage: perseus-redirect replay MANIFEST LOG...")
	}
	idx, err := readManifest(args[0])
	if err != nil {
		return err
	}
	mp, err := loadMapping()
	if err != nil {
		return err
	}
	var readers []io.Reader
	for _, p := range args[1:] {
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		readers = append(readers, f)
	}
	rep, err := replay.Run(io.MultiReader(readers...), idx, mp)
	if err != nil {
		return err
	}
	rep.Write(os.Stdout, 40)
	return nil
}

func checkMapping(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: perseus-redirect check-mapping MANIFEST")
	}
	idx, err := readManifest(args[0])
	if err != nil {
		return err
	}
	mp, err := loadMapping()
	if err != nil {
		return err
	}
	counts := map[resolve.Outcome]int{}
	var unresolved []string
	for _, row := range mp.Rows {
		if row.PerseusID == "" {
			continue
		}
		res := resolve.Resolve(resolve.Identifier{Kind: resolve.KindText, Value: row.PerseusID}, idx, mp)
		counts[res.Outcome]++
		if !res.Resolved() {
			unresolved = append(unresolved, fmt.Sprintf("%s line %d: Perseus:text:%s -> %s (%s)", row.Sheet, row.Line, row.PerseusID, row.URN, row.Language))
		}
	}
	fmt.Printf("text-id rows by outcome: exact=%d family=%d work-language=%d work=%d unresolved=%d\n\n",
		counts[resolve.Exact], counts[resolve.Family], counts[resolve.WorkLanguage], counts[resolve.Work], counts[resolve.Unresolved])
	fmt.Printf("data problems (%d):\n", len(mp.Problems))
	for _, p := range mp.Problems {
		fmt.Println("  " + p)
	}
	fmt.Printf("\nrows that don't resolve against this manifest (%d):\n", len(unresolved))
	for _, u := range unresolved {
		fmt.Println("  " + u)
	}
	return nil
}
