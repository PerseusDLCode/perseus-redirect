// Package manifest parses and validates MVP's /cts-urns.json and indexes it
// for case-insensitive lookup.
//
// The contract is defined by _build_cts_urns in MinimumViablePerseus
// (src/mvp/site/catalog_tree.py).
package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// SchemaVersion is the only cts-urns.json schema this server understands.
const SchemaVersion = 1

type Version struct {
	Href         string `json:"href"`
	Kind         string `json:"kind"`
	Language     string `json:"language"`
	Experimental bool   `json:"experimental"`
	URN          string `json:"-"` // the version URN as published
}

// Manifest is cts-urns.json as published.
type Manifest struct {
	SchemaVersion int                 `json:"schema_version"`
	Versions      map[string]Version  `json:"versions"`
	Families      map[string]string   `json:"families"`
	Works         map[string][]string `json:"works"`
}

// Index is a validated manifest with every key lower-cased, so lookups don't
// depend on how a legacy link happened to capitalise "greekLit".
type Index struct {
	versions map[string]Version
	families map[string]string   // lower family key -> version URN as published
	works    map[string][]string // lower work key -> version URNs as published, best first
	Count    int                 // number of versions
}

// Parse decodes and validates a manifest and builds its lookup index.
func Parse(b []byte) (*Index, error) {
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if m.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("unsupported schema_version %d (want %d)", m.SchemaVersion, SchemaVersion)
	}
	if len(m.Versions) == 0 {
		return nil, errors.New("manifest lists no versions")
	}
	idx := &Index{
		versions: make(map[string]Version, len(m.Versions)),
		families: make(map[string]string, len(m.Families)),
		works:    make(map[string][]string, len(m.Works)),
		Count:    len(m.Versions),
	}
	for urn, v := range m.Versions {
		if err := CheckHref(v.Href); err != nil {
			return nil, fmt.Errorf("versions[%q]: %w", urn, err)
		}
		v.URN = urn
		idx.versions[strings.ToLower(urn)] = v
	}
	for fam, urn := range m.Families {
		key := strings.ToLower(urn)
		if _, ok := idx.versions[key]; !ok {
			return nil, fmt.Errorf("families[%q] = %q is not a listed version", fam, urn)
		}
		idx.families[strings.ToLower(fam)] = urn
	}
	for work, urns := range m.Works {
		versions := make([]string, 0, len(urns))
		for _, urn := range urns {
			key := strings.ToLower(urn)
			if _, ok := idx.versions[key]; !ok {
				return nil, fmt.Errorf("works[%q] lists %q, which is not a listed version", work, urn)
			}
			versions = append(versions, urn)
		}
		if len(versions) > 0 {
			idx.works[strings.ToLower(work)] = versions
		}
	}
	return idx, nil
}

// CheckHref insists on a root-relative path, so a bad manifest can never turn
// this server into an open redirect.
func CheckHref(h string) error {
	if !strings.HasPrefix(h, "/") || strings.HasPrefix(h, "//") || strings.HasPrefix(h, "/\\") {
		return fmt.Errorf("href %q is not a root-relative path", h)
	}
	for _, r := range h {
		if r <= ' ' || r == 0x7f || r == '\\' {
			return fmt.Errorf("href %q contains a disallowed character", h)
		}
	}
	return nil
}

// Version looks up a version URN (any case).
func (x *Index) Version(urn string) (Version, bool) {
	v, ok := x.versions[strings.ToLower(urn)]
	return v, ok
}

// Family returns the newest curated version in a version family (a version
// URN with its trailing digits removed).
func (x *Index) Family(family string) (string, Version, bool) {
	urn, ok := x.families[strings.ToLower(family)]
	if !ok {
		return "", Version{}, false
	}
	return urn, x.versions[strings.ToLower(urn)], true
}

// Work returns a work's version URNs, best first.
func (x *Index) Work(work string) []string {
	return x.works[strings.ToLower(work)]
}
