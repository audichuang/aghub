package mcp

// lib/mcp-search.ts: the list is ordered by Fuse 7.5.0's score, so its scoring
// is ported as it is, UTF-16 units included. testdata/search.mjs records what
// Fuse answers.

import (
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/audichuang/aghub/go-desktop/internal/page"
)

const (
	searchThreshold = 0.4
	searchDistance  = 100
	// Number.EPSILON, what Fuse scores an exact match as.
	exactScore = 0x1p-52
)

// The keys items.name, items.source and items.agent, weights 2, 1 and 1.
var searchWeights = [3]float64{.5, .25, .25}

// rank keeps the groups query finds, best score first; a blank query keeps all.
func rank(groups []page.McpGroup, query string) []page.McpGroup {
	if strings.TrimSpace(query) == "" {
		return groups
	}
	pattern := units(query)
	type found struct {
		group page.McpGroup
		score float64
	}
	var out []found
	for _, g := range groups {
		score, any := 1.0, false
		for key, weight := range searchWeights {
			for _, m := range g.Items {
				value := [3]string{m.Name, "", deref(m.Agent)}[key]
				if key == 1 && m.Source != nil {
					value = string(*m.Source)
				}
				if strings.TrimSpace(value) == "" {
					continue
				}
				if s, ok := bitapSearch(units(value), pattern); ok {
					if s == 0 {
						s = exactScore
					}
					score *= math.Pow(s, weight*fieldNorm(value))
					any = true
				}
			}
		}
		if any {
			out = append(out, found{g, score})
		}
	}
	// Stable, so equal scores keep the list's order.
	slices.SortStableFunc(out, func(a, b found) int {
		switch {
		case a.score < b.score:
			return -1
		case a.score > b.score:
			return 1
		}
		return 0
	})
	shown := make([]page.McpGroup, len(out))
	for i, f := range out {
		shown[i] = f.group
	}
	return shown
}

func units(s string) []uint16 { return utf16.Encode([]rune(strings.ToLower(s))) }

// fieldNorm makes a match in a short value count for more.
func fieldNorm(value string) float64 {
	words := len(strings.FieldsFunc(value, func(r rune) bool {
		return r == ' ' || r == 0xa0 || r != 0x85 && r < 0x80 && unicode.IsSpace(r)
	}))
	return math.Round(1000/math.Sqrt(float64(max(words, 1)))) / 1000
}

// bitapSearch is BitapSearch.searchIn: patterns over 32 units are searched in
// pieces.
func bitapSearch(text, pattern []uint16) (score float64, ok bool) {
	if slices.Equal(text, pattern) {
		return 0, true
	}
	var starts []int
	for at := 0; at+32 <= len(pattern); at += 32 {
		starts = append(starts, at)
	}
	switch {
	case len(pattern) <= 32:
		starts = []int{0}
	case len(pattern)%32 != 0:
		starts = append(starts, len(pattern)-32)
	}
	total := 0.0
	for _, at := range starts {
		s, found := bitap(text, pattern[at:min(at+32, len(pattern))], at)
		total += s
		ok = ok || found
	}
	if !ok {
		return 1, false
	}
	return total / float64(len(starts)), true
}

// bitap finds pattern, of 32 units at most, in text near location.
func bitap(text, pattern []uint16, location int) (score float64, ok bool) {
	n, size := len(pattern), len(text)
	expected := max(0, min(location, size))
	calc := func(errors, at int) float64 {
		return float64(errors)/float64(n) + math.Abs(float64(expected-at))/searchDistance
	}
	alphabet := map[uint16]uint32{}
	for i, u := range pattern {
		alphabet[u] |= 1 << (n - i - 1)
	}
	threshold := searchThreshold
	for from := expected; from+n <= size; {
		if !slices.Equal(text[from:from+n], pattern) {
			from++
			continue
		}
		threshold = min(calc(0, from), threshold)
		from += n
	}
	best, final := -1, 1.0
	var last []uint32
	at := func(a []uint32, i int) uint32 {
		if i < len(a) {
			return a[i]
		}
		return 0
	}
	binMax := n + size
	for errors := range n {
		binMin, binMid := 0, binMax
		for binMin < binMid {
			if calc(errors, expected+binMid) <= threshold {
				binMin = binMid
			} else {
				binMax = binMid
			}
			binMid = (binMax-binMin)/2 + binMin
		}
		binMax = binMid
		start := max(1, expected-binMid+1)
		finish := min(expected+binMid, size) + n
		bits := make([]uint32, finish+2)
		bits[finish+1] = 1<<errors - 1
		for j := finish; j >= start; j-- {
			var char uint32
			if j-1 < size {
				char = alphabet[text[j-1]]
			}
			bits[j] = (bits[j+1]<<1 | 1) & char
			if errors > 0 {
				bits[j] |= (at(last, j+1)|at(last, j))<<1 | 1 | at(last, j+1)
			}
			if bits[j]&(1<<(n-1)) == 0 {
				continue
			}
			final = calc(errors, j-1)
			if final <= threshold {
				threshold, best = final, j-1
				if best <= expected {
					break
				}
				start = max(1, 2*expected-best)
			}
		}
		if calc(errors+1, expected) > threshold {
			break
		}
		last = bits
	}
	return max(0.001, final), best >= 0
}
