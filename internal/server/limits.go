package server

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// RateLimiter is a per-client token bucket. Every response this server sends
// is cheap, so the limit exists to stop one client from monopolising it, not
// to protect a fragile backend.
type RateLimiter struct {
	Rate     float64 // tokens per second
	Burst    float64
	MaxIPs   int // cap on tracked clients; the table resets when it fills
	mu       sync.Mutex
	buckets  map[netip.Addr]*bucket
	lastScan time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

// Allow reports whether a request from addr may proceed.
func (l *RateLimiter) Allow(addr netip.Addr, now time.Time) bool {
	if l == nil || l.Rate <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = map[netip.Addr]*bucket{}
	}
	if now.Sub(l.lastScan) > time.Minute {
		// Drop clients whose bucket has refilled: they're indistinguishable
		// from new ones. Bounds memory under a spray of distinct addresses.
		full := time.Duration(l.Burst / l.Rate * float64(time.Second))
		for a, b := range l.buckets {
			if now.Sub(b.last) > full {
				delete(l.buckets, a)
			}
		}
		l.lastScan = now
	}
	b, ok := l.buckets[addr]
	if !ok {
		if l.MaxIPs > 0 && len(l.buckets) >= l.MaxIPs {
			l.buckets = map[netip.Addr]*bucket{}
		}
		b = &bucket{tokens: l.Burst, last: now}
		l.buckets[addr] = b
	}
	b.tokens = min(l.Burst, b.tokens+now.Sub(b.last).Seconds()*l.Rate)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// ClientIP returns the address to rate-limit by. X-Forwarded-For is only
// believed when the connection comes from a trusted proxy (the load
// balancer); then the rightmost untrusted hop is the client.
func ClientIP(r *http.Request, trusted []netip.Prefix) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	addr = addr.Unmap()
	if !isTrusted(addr, trusted) {
		return addr
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		hop = hop.Unmap()
		if !isTrusted(hop, trusted) {
			return hop
		}
		addr = hop
	}
	return addr
}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// LimitListener caps concurrent connections: past the cap, Accept waits
// until one closes, so a flood queues in the kernel backlog instead of
// exhausting file descriptors.
func LimitListener(l net.Listener, n int) net.Listener {
	if n <= 0 {
		return l
	}
	return &limitListener{Listener: l, sem: make(chan struct{}, n)}
}

type limitListener struct {
	net.Listener
	sem chan struct{}
}

func (l *limitListener) Accept() (net.Conn, error) {
	l.sem <- struct{}{}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.sem
		return nil, err
	}
	return &limitConn{Conn: c, release: func() { <-l.sem }}, nil
}

type limitConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}
