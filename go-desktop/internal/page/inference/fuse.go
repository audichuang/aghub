package inference

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode/utf16"
)

// Fuse.js 7.5 as the page sets it up (ignoreLocation, sorted by score).
// logic.Matches is the same test without a score to sort by.

// fuseKey is one searched field of an item, of one value or several.
type fuseKey[T any] struct {
	weight float64
	values func(T) []string
}

// fuse are the items the query is found in, the best first; all of them, as
// they are, for a blank one.
func fuse[T any](query string, items []T, threshold float64, keys ...fuseKey[T]) []T {
	query = strings.TrimSpace(query)
	if query == "" {
		return items
	}
	pattern := utf16.Encode([]rune(strings.ToLower(query)))
	total := 0.0
	for _, k := range keys {
		total += k.weight
	}
	type hit struct {
		item  T
		score float64
	}
	var hits []hit
	for _, item := range items {
		score, found := 1.0, false
		for _, k := range keys {
			for _, value := range k.values(item) {
				if strings.TrimSpace(value) == "" {
					continue
				}
				s, ok := bitapScore(utf16.Encode([]rune(strings.ToLower(value))), pattern, threshold)
				if !ok {
					continue
				}
				if s == 0 {
					s = math.Nextafter(1, 2) - 1 // Number.EPSILON
				}
				score *= math.Pow(s, k.weight/total*fieldNorm(value))
				found = true
			}
		}
		if found {
			hits = append(hits, hit{item, score})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return cmp.Compare(a.score, b.score) })
	out := make([]T, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return out
}

// fieldNorm makes a match in a short field count for more.
func fieldNorm(value string) float64 {
	tokens := len(strings.FieldsFunc(value, func(r rune) bool { return r >= 9 && r <= 13 || r == ' ' || r == 160 }))
	return math.Round(1000/math.Sqrt(float64(max(tokens, 1)))) / 1000
}

// bitapScore is how well pattern is found anywhere in text, 0 for the same
// text. A pattern over 32 units is searched in chunks, as Fuse does.
func bitapScore(text, pattern []uint16, threshold float64) (float64, bool) {
	if slices.Equal(text, pattern) {
		return 0, true
	}
	var chunks [][]uint16
	if len(pattern) <= 32 {
		chunks = [][]uint16{pattern}
	} else {
		rest := len(pattern) % 32
		for i := 0; i < len(pattern)-rest; i += 32 {
			chunks = append(chunks, pattern[i:i+32])
		}
		if rest > 0 {
			chunks = append(chunks, pattern[len(pattern)-32:])
		}
	}
	sum, found := 0.0, false
	for _, chunk := range chunks {
		errors, ok := bitapErrors(text, chunk, threshold)
		if !ok {
			sum++
			continue
		}
		sum += max(.001, float64(errors)/float64(len(chunk)))
		found = true
	}
	return sum / float64(len(chunks)), found
}

// bitapErrors is the fewest edits with which pattern, of 1 to 32 units, is in
// text, if that share of it is within threshold.
func bitapErrors(text, pattern []uint16, threshold float64) (int, bool) {
	m, n := len(pattern), len(text)
	alphabet := map[uint16]uint32{}
	for i, u := range pattern {
		alphabet[u] |= 1 << (m - i - 1)
	}
	var last []uint32
	for errors := 0; errors < m && float64(errors)/float64(m) <= threshold; errors++ {
		row := make([]uint32, n+m+2)
		row[n+m+1] = 1<<errors - 1
		for j := n + m; j >= 1; j-- {
			var char uint32
			if j-1 < n {
				char = alphabet[text[j-1]]
			}
			row[j] = (row[j+1]<<1 | 1) & char
			if errors > 0 {
				row[j] |= (last[j+1]|last[j])<<1 | 1 | last[j+1]
			}
			if row[j]&(1<<(m-1)) != 0 {
				return errors, true
			}
		}
		last = row
	}
	return 0, false
}
