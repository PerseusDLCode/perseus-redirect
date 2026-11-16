package server

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Stats counts outcomes and the most-requested unresolved identifiers, and
// logs a summary per window instead of a line per request: a bot flood can't
// fill the disk, and missing texts still surface.
type Stats struct {
	MaxDistinct int // unresolved identifiers tracked per window

	mu         sync.Mutex
	total      map[string]int64
	window     map[string]int64
	unresolved map[string]int64
	started    time.Time
	windowFrom time.Time
}

func NewStats() *Stats {
	now := time.Now()
	return &Stats{
		MaxDistinct: 5000,
		total:       map[string]int64{},
		window:      map[string]int64{},
		unresolved:  map[string]int64{},
		started:     now,
		windowFrom:  now,
	}
}

// Record counts one request. label is the outcome or category; id is set for
// unresolved identifiers.
func (s *Stats) Record(label, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total[label]++
	s.window[label]++
	if id == "" {
		return
	}
	if len(id) > 200 {
		id = id[:200]
	}
	if _, ok := s.unresolved[id]; ok || len(s.unresolved) < s.MaxDistinct {
		s.unresolved[id]++
	}
}

// Totals returns counts since start.
func (s *Stats) Totals() (map[string]int64, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]int64, len(s.total))
	for k, v := range s.total {
		out[k] = v
	}
	return out, s.started
}

// Flush returns a summary of the window since the last flush and starts a
// new one. It returns "" if nothing happened.
func (s *Stats) Flush(top int) string {
	s.mu.Lock()
	window, unresolved, from := s.window, s.unresolved, s.windowFrom
	s.window, s.unresolved, s.windowFrom = map[string]int64{}, map[string]int64{}, time.Now()
	s.mu.Unlock()
	if len(window) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "requests since %s:", from.UTC().Format(time.RFC3339))
	for _, kv := range sorted(window) {
		fmt.Fprintf(&b, " %s=%d", kv.k, kv.v)
	}
	if len(unresolved) > 0 {
		b.WriteString("; top unresolved:")
		for i, kv := range sorted(unresolved) {
			if i == top {
				break
			}
			fmt.Fprintf(&b, " %s (%d)", kv.k, kv.v)
		}
	}
	return b.String()
}

type kv struct {
	k string
	v int64
}

func sorted(m map[string]int64) []kv {
	out := make([]kv, 0, len(m))
	for k, v := range m {
		out = append(out, kv{k, v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].v != out[j].v {
			return out[i].v > out[j].v
		}
		return out[i].k < out[j].k
	})
	return out
}
