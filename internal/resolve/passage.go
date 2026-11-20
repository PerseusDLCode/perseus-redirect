package resolve

import (
	"regexp"
	"strconv"
	"strings"
)

// FindChunk picks, from a version's chunk passages (MVP's
// /urn:cts:<version>/chunks.json, in reading order), the chunk a cited
// passage lands on. It mirrors floorChunk in MVP's citationJump.js, so a
// legacy link lands where the site's own "jump to citation" box would:
//
//  1. a chunk whose passage is the citation itself;
//  2. the first chunk the citation is a prefix of ("5.4" against
//     section-level chunks lands on "5.4.1");
//  3. the last chunk starting at or before the citation ("5.4" against
//     book-level chunks lands on "5"; line 40 against chunks starting at
//     lines 1 and 33 lands on "33").
//
// Rule 3 is stricter than citationJump.js: the chunk must be in the same
// top-level division as the citation, or both must be flat numbers (lines,
// cards). Otherwise a citation in another scheme, or past the end of the
// text, would land on an unrelated page: Stephanus "514a" against the
// Republic's book.page chunks would floor to the last page of book 10.
//
// It reports false when none applies (the citation precedes every chunk,
// isn't numeric and matches no chunk exactly, or names a division the
// version doesn't have); the caller then uses the first page.
func FindChunk(passages []string, target string) (string, bool) {
	if target == "" || len(passages) == 0 {
		return "", false
	}
	for _, p := range passages {
		if p != "" && strings.EqualFold(p, target) {
			return p, true
		}
	}
	tk, ok := citationKey(target, true)
	if !ok {
		return "", false
	}
	var prefix, floor string
	var prefixKey, floorKey []int
	for _, p := range passages {
		k, ok := citationKey(p, false)
		if !ok || p == "" {
			continue
		}
		if len(k) >= len(tk) && equalInts(k[:len(tk)], tk) && (prefixKey == nil || compareKeys(k, prefixKey) < 0) {
			prefix, prefixKey = p, k
		}
		if compareKeys(k, tk) <= 0 && (floorKey == nil || compareKeys(k, floorKey) > 0) {
			floor, floorKey = p, k
		}
	}
	if prefixKey != nil {
		return prefix, true
	}
	if floorKey != nil && (floorKey[0] == tk[0] || len(floorKey) == 1 && len(tk) == 1) {
		return floor, true
	}
	return "", false
}

var digits = regexp.MustCompile(`\d+`)

// citationKey turns "4.43.4" (or a range's start, "1-48") into [4 43 4],
// reading the first run of digits in each part as citationJump.js's startKey
// does ("12a" -> 12, "pr" -> 0). strict rejects parts without digits, so a
// non-numeric citation never floor-matches.
func citationKey(p string, strict bool) ([]int, bool) {
	p, _, _ = strings.Cut(p, "-")
	parts := strings.Split(p, ".")
	key := make([]int, len(parts))
	for i, part := range parts {
		d := digits.FindString(part)
		if d == "" {
			if strict {
				return nil, false
			}
			continue
		}
		n, err := strconv.Atoi(d)
		if err != nil {
			return nil, false
		}
		key[i] = n
	}
	return key, true
}

func compareKeys(a, b []int) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return len(a) - len(b)
}

func equalInts(a, b []int) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
