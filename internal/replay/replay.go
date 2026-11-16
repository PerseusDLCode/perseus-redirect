// Package replay runs access-log requests through the router offline, to
// measure how much real legacy traffic resolves.
package replay

import (
	"bufio"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/PerseusDLCode/perseus-redirect/internal/manifest"
	"github.com/PerseusDLCode/perseus-redirect/internal/mapping"
	"github.com/PerseusDLCode/perseus-redirect/internal/resolve"
	"github.com/PerseusDLCode/perseus-redirect/internal/server"
)

// requestLine matches the quoted request of a Combined Log Format line.
var requestLine = regexp.MustCompile(`"(GET|HEAD) (\S+) HTTP/[0-9.]+"`)

// Report is the outcome of a replay.
type Report struct {
	Lines, Requests int
	Labels          map[string]int
	Unresolved      map[string]int
}

// Run replays every GET/HEAD in r.
func Run(r io.Reader, idx *manifest.Index, mp *mapping.Mapping) (*Report, error) {
	rep := &Report{Labels: map[string]int{}, Unresolved: map[string]int{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		rep.Lines++
		m := requestLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		rep.Requests++
		target := m[2]
		if u, err := url.Parse(target); err == nil && u.IsAbs() {
			target = u.RequestURI()
		}
		path, rawQuery, _ := strings.Cut(target, "?")
		if p, err := url.PathUnescape(path); err == nil {
			path = p
		}
		d := server.Route(path, rawQuery, idx, mp)
		label := string(d.Category)
		if d.Result.Outcome != "" {
			label = string(d.Result.Outcome)
		}
		rep.Labels[label]++
		if d.Category == server.CatUnresolved && d.ID.Kind != resolve.KindNone {
			rep.Unresolved[d.ID.String()]++
		}
	}
	return rep, sc.Err()
}

// Write prints the report, with the top n unresolved identifiers.
func (rep *Report) Write(w io.Writer, n int) {
	fmt.Fprintf(w, "%d lines, %d GET/HEAD requests\n\n", rep.Lines, rep.Requests)
	reading := 0
	for _, l := range []string{"exact", "family", "work-language", "work", "unresolved", "no-identifier"} {
		reading += rep.Labels[l]
	}
	fmt.Fprintln(w, "outcome          requests")
	for _, kv := range sortedCounts(rep.Labels) {
		fmt.Fprintf(w, "%-16s %8d\n", kv.k, kv.v)
	}
	if reading > 0 {
		resolved := reading - rep.Labels["unresolved"] - rep.Labels["no-identifier"]
		fmt.Fprintf(w, "\nreading-view requests: %d, resolved: %d (%.1f%%)\n", reading, resolved, 100*float64(resolved)/float64(reading))
	}
	if len(rep.Unresolved) > 0 {
		fmt.Fprintf(w, "\ntop unresolved identifiers (%d distinct):\n", len(rep.Unresolved))
		for i, kv := range sortedCounts(rep.Unresolved) {
			if i == n {
				break
			}
			fmt.Fprintf(w, "%8d  %s\n", kv.v, kv.k)
		}
	}
}

type kv struct {
	k string
	v int
}

func sortedCounts(m map[string]int) []kv {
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
