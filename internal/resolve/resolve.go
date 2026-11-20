// Package resolve turns a legacy Perseus request into an MVP first-page path,
// plus the passage a CTS URN cited (see FindChunk). Everything here is a pure function of (request, manifest, mapping), so it
// can be unit-tested and replayed against access logs without a server.
package resolve

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/PerseusDLCode/perseus-redirect/internal/manifest"
	"github.com/PerseusDLCode/perseus-redirect/internal/mapping"
)

// Kind of identifier found in a request.
type Kind int

const (
	KindNone Kind = iota
	KindCTS       // urn:cts:...
	KindText      // Perseus:text:...
	KindABO       // Perseus:abo:...
)

// Identifier is the text identifier carried by a request, with any passage
// still attached (resolution drops it).
type Identifier struct {
	Kind  Kind
	Value string // from "urn:cts:" / the text id / the ABO triple onwards
}

func (id Identifier) String() string {
	switch id.Kind {
	case KindCTS:
		return id.Value
	case KindText:
		return "Perseus:text:" + id.Value
	case KindABO:
		return "Perseus:abo:" + id.Value
	}
	return ""
}

// Outcome is how a request was resolved; it labels stats and log replay.
type Outcome string

const (
	Exact        Outcome = "exact"         // the version is deployed
	Family       Outcome = "family"        // a renumbered version in the same family
	WorkLanguage Outcome = "work-language" // another version of the work in the same language
	Work         Outcome = "work"          // the work's best version (work-level ids only)
	Unresolved   Outcome = "unresolved"    // had an identifier, found no target
	NoIdentifier Outcome = "no-identifier" // a reading view with nothing to resolve
)

// Result of resolving an identifier.
type Result struct {
	Outcome Outcome
	Href    string // root-relative MVP path of the version's first page, when resolved
	URN     string // the CTS URN the identifier resolved through, if any
	Passage string // the passage a CTS URN cited (start of a range), if any
}

// Resolved reports whether the result has a target.
func (r Result) Resolved() bool { return r.Href != "" }

// Extract finds the identifier in a request. rawQuery is the undecoded query
// string; path may be decoded or not. The doc and urn query parameters win
// over the path.
func Extract(path, rawQuery string) Identifier {
	for _, want := range []string{"doc", "urn"} {
		for _, pair := range strings.Split(rawQuery, "&") {
			k, v, _ := strings.Cut(pair, "=")
			if strings.EqualFold(decode(k), want) {
				if id := Classify(decode(v)); id.Kind != KindNone {
					return id
				}
			}
		}
	}
	return Classify(decode(path))
}

// decode percent-decodes repeatedly, so double-encoded links
// ("Perseus%253Atext") come out right. Malformed escapes are left as they are.
func decode(s string) string {
	for range 3 {
		if !strings.Contains(s, "%") && !strings.Contains(s, "+") {
			break
		}
		d, err := url.QueryUnescape(s)
		if err != nil || d == s {
			break
		}
		s = d
	}
	return s
}

var (
	ctsMarker  = regexp.MustCompile(`(?i)urn:cts:`)
	textMarker = regexp.MustCompile(`(?i)perseus:text:`)
	aboRe      = regexp.MustCompile(`(?i)perseus:abo:([a-z]+),([a-z0-9]+),([a-z0-9]+)`)
	// An identifier ends at the first character that can't be part of one.
	idEnd = regexp.MustCompile(`[\s/?&#"'<>\\]`)
)

// Classify picks the identifier out of a decoded value. A CTS URN wins over a
// Perseus id glued onto it, and the last "urn:cts:" wins over a duplicated
// prefix ("urn:cts:greekLit:urn:cts:greekLit:tlg0006...").
func Classify(v string) Identifier {
	if locs := ctsMarker.FindAllStringIndex(v, -1); locs != nil {
		s := cut(v[locs[len(locs)-1][0]:])
		return Identifier{Kind: KindCTS, Value: "urn:cts:" + s[len("urn:cts:"):]}
	}
	if loc := textMarker.FindStringIndex(v); loc != nil {
		if s := cut(v[loc[1]:]); s != "" {
			return Identifier{Kind: KindText, Value: s}
		}
	}
	if m := aboRe.FindStringSubmatch(v); m != nil {
		return Identifier{Kind: KindABO, Value: strings.ToLower(m[1] + "," + m[2] + "," + m[3])}
	}
	return Identifier{}
}

func cut(s string) string {
	if loc := idEnd.FindStringIndex(s); loc != nil {
		s = s[:loc[0]]
	}
	return s
}

// Resolve maps an identifier to an MVP page.
func Resolve(id Identifier, idx *manifest.Index, mp *mapping.Mapping) Result {
	switch id.Kind {
	case KindCTS:
		r := resolveURN(id.Value, "", idx)
		if r.Resolved() {
			r.Passage = urnPassage(id.Value)
		}
		return r
	case KindText:
		tokens := strings.Split(strings.Trim(id.Value, ":"), ":")
		if !mapping.TextIDPattern(tokens[0]) {
			return Result{Outcome: Unresolved}
		}
		row, ok := mp.LookupText(tokens)
		if !ok {
			return Result{Outcome: Unresolved}
		}
		return resolveURN(row.URN, normLang(row.Language), idx)
	case KindABO:
		return resolveABO(id.Value, idx, mp)
	}
	return Result{Outcome: NoIdentifier}
}

// resolveURN resolves a CTS URN (any passage is dropped). lang, if set, is the
// language the caller knows the target must be in.
func resolveURN(urn, lang string, idx *manifest.Index) Result {
	parts := strings.Split(urn, ":")
	if len(parts) < 4 || !strings.EqualFold(parts[0], "urn") || !strings.EqualFold(parts[1], "cts") {
		return Result{Outcome: Unresolved}
	}
	segs := strings.Split(parts[3], ".")
	if len(segs) < 2 || segs[0] == "" || segs[1] == "" {
		return Result{Outcome: Unresolved}
	}
	work := "urn:cts:" + parts[2] + ":" + segs[0] + "." + segs[1]

	if len(segs) == 2 || segs[2] == "" {
		versions := idx.Work(work)
		if len(versions) == 0 {
			return Result{Outcome: Unresolved}
		}
		if lang != "" {
			if r, ok := byLanguage(versions, lang, idx); ok {
				return r
			}
		}
		v, _ := idx.Version(versions[0])
		return Result{Outcome: Work, Href: v.Href, URN: versions[0]}
	}

	version := work + "." + segs[2]
	if v, ok := idx.Version(version); ok {
		return Result{Outcome: Exact, Href: v.Href, URN: v.URN}
	}
	if target, v, ok := idx.Family(strings.TrimRight(version, "0123456789")); ok {
		return Result{Outcome: Family, Href: v.Href, URN: target}
	}
	// Same work, same language, different family (perseus-lat1 deployed as
	// another edition's lat2). Never another language: an English link must
	// not land on the Greek.
	if lang == "" {
		lang = versionLanguage(segs[2])
	}
	if lang != "" {
		if r, ok := byLanguage(idx.Work(work), lang, idx); ok {
			r.Outcome = WorkLanguage
			return r
		}
	}
	return Result{Outcome: Unresolved}
}

// urnPassage returns the passage component of a CTS URN, reduced to where
// the reader should land: the start of a range, without a subreference.
// "urn:cts:greekLit:tlg0012.tlg001.perseus-grc2:1.1@μῆνιν-1.10" -> "1.1".
func urnPassage(urn string) string {
	parts := strings.SplitN(urn, ":", 5)
	if len(parts) < 5 {
		return ""
	}
	p, _, _ := strings.Cut(parts[4], "@")
	p, _, _ = strings.Cut(p, "-")
	return strings.Trim(strings.TrimSpace(p), ".")
}

func byLanguage(versions []string, lang string, idx *manifest.Index) (Result, bool) {
	for _, urn := range versions {
		if v, ok := idx.Version(urn); ok && normLang(v.Language) == lang {
			return Result{Outcome: Work, Href: v.Href, URN: urn}, true
		}
	}
	return Result{}, false
}

// ABO prefixes whose CTS namespace is known. Anything else resolves only
// through the spreadsheet.
var aboNamespace = map[string]string{"tlg": "greekLit", "phi": "latinLit", "stoa": "latinLit"}

// resolveABO tries the works the spreadsheet maps the ABO to (most-supported
// first), then the mechanical conversion (tlg,0012,001 ->
// urn:cts:greekLit:tlg0012.tlg001). An ABO names a work, not a version, so
// it lands on the work's best version.
func resolveABO(abo string, idx *manifest.Index, mp *mapping.Mapping) Result {
	p := strings.Split(abo, ",")
	var candidates []string
	for _, w := range mp.ABOWorks(abo) {
		candidates = append(candidates, w.URN)
	}
	if ns, ok := aboNamespace[p[0]]; ok && len(p) == 3 {
		mech := "urn:cts:" + ns + ":" + p[0] + p[1] + "." + p[0] + p[2]
		votes := mp.ABOWorks(abo)
		// The sheet wins when it has a clear answer: it knows about works
		// whose CTS id isn't the mechanical one (phi,0588,001 ->
		// phi0588.abo001), and its majority outvotes a stray row (it maps
		// tlg,0003,001 to Apollonius once). The conversion breaks ties.
		if len(votes) == 0 || len(votes) > 1 && votes[0].Votes == votes[1].Votes {
			candidates = append([]string{mech}, candidates...)
		} else {
			candidates = append(candidates, mech)
		}
	}
	for _, work := range candidates {
		if versions := idx.Work(work); len(versions) > 0 {
			v, _ := idx.Version(versions[0])
			return Result{Outcome: Work, Href: v.Href, URN: versions[0]}
		}
	}
	return Result{Outcome: Unresolved}
}

// versionLanguage reads the language from a version id: "perseus-grc2" -> "grc".
func versionLanguage(versionID string) string {
	s := strings.TrimRight(versionID, "0123456789")
	if i := strings.LastIndex(s, "-"); i >= 0 {
		return normLang(s[i+1:])
	}
	return ""
}

var langAliases = map[string]string{
	"grc": "grc", "greek": "grc", "gr": "grc",
	"lat": "lat", "latin": "lat", "la": "lat",
	"eng": "eng", "english": "eng", "en": "eng",
	"deu": "deu", "ger": "deu", "german": "deu", "de": "deu",
	"fra": "fra", "fre": "fra", "french": "fra", "fr": "fra",
	"ita": "ita", "italian": "ita", "it": "ita",
	"spa": "spa", "spanish": "spa", "es": "spa",
}

func normLang(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if v, ok := langAliases[s]; ok {
		return v
	}
	return s
}
