package logic

import (
	"math"
	"slices"
	"strings"
	"unicode/utf16"
)

// Matches is Fuse.js's Bitap test with the options of src/lib/skill-search.ts and
// mcp-search.ts (threshold 0.4, location 0, distance 100), over UTF-16 units as
// JavaScript strings are. Only whether a text matches is ported: the lists sort
// by name, so Fuse's ranking never shows.
//
// The prototype's internal/app/search.go holds the same code and should go.
func Matches(query, text string) bool {
	// Fuse answers a blank query with everything,
	if strings.TrimSpace(query) == "" {
		return true
	}
	// and does not index a blank field.
	if strings.TrimSpace(text) == "" {
		return false
	}
	pattern := utf16.Encode([]rune(strings.ToLower(query)))
	hay := utf16.Encode([]rune(strings.ToLower(text)))
	if slices.Equal(pattern, hay) {
		return true
	}
	// Fuse cuts a long pattern into chunks of 32, the last one overlapping,
	// expects each where it sits in the pattern, and takes a match of any.
	const bits = 32
	if len(pattern) <= bits {
		return bitap(hay, pattern, 0)
	}
	rest := len(pattern) % bits
	for i := 0; i < len(pattern)-rest; i += bits {
		if bitap(hay, pattern[i:i+bits], i) {
			return true
		}
	}
	return rest > 0 && bitap(hay, pattern[len(pattern)-bits:], len(pattern)-bits)
}

func bitap(text, pattern []uint16, location int) bool {
	const threshold, distance = 0.4, 100.0
	m, n := len(pattern), len(text)
	if m == 0 {
		return false
	}
	expected := max(0, min(location, n))
	score := func(errors, at int) float64 {
		return float64(errors)/float64(m) + math.Abs(float64(expected-at))/distance
	}
	current := threshold
	for from := expected; ; {
		i := index(text, pattern, from)
		if i < 0 {
			break
		}
		current = math.Min(score(0, i), current)
		from = i + m
	}
	alphabet := map[uint16]uint32{}
	for i, r := range pattern {
		alphabet[r] |= 1 << (m - i - 1)
	}
	var last []uint32
	binMax := m + n
	mask := uint32(1) << (m - 1)
	for i := 0; i < m; i++ {
		lo, mid := 0, binMax
		for lo < mid {
			if score(i, expected+mid) <= current {
				lo = mid
			} else {
				binMax = mid
			}
			mid = (binMax-lo)/2 + lo
		}
		binMax = mid
		start, finish := max(1, expected-mid+1), min(expected+mid, n)+m
		row := make([]uint32, finish+2)
		row[finish+1] = 1<<i - 1
		for j := finish; j >= start; j-- {
			var char uint32
			if j-1 < n {
				char = alphabet[text[j-1]]
			}
			row[j] = (row[j+1]<<1 | 1) & char
			if i > 0 {
				row[j] |= (at(last, j+1)|at(last, j))<<1 | 1 | at(last, j+1)
			}
			// The first hit settles it; Fuse looks on only to rank.
			if row[j]&mask != 0 && score(i, j-1) <= current {
				return true
			}
		}
		if score(i+1, expected) > current {
			break
		}
		last = row
	}
	return false
}

// at reads past the end as JavaScript reads a hole in an array: as zero.
func at(row []uint32, i int) uint32 {
	if i < len(row) {
		return row[i]
	}
	return 0
}

func index(text, pattern []uint16, from int) int {
	for i := from; i+len(pattern) <= len(text); i++ {
		if slices.Equal(text[i:i+len(pattern)], pattern) {
			return i
		}
	}
	return -1
}

// SkillMatches is the skill list's filter: the name or the description.
func SkillMatches(query, name, description string) bool {
	return trim(query) == "" || Matches(query, name) || Matches(query, description)
}

// McpGroupMatches searches the rows of one merged server: name, source, agent.
func McpGroupMatches(query string, rows []McpRow) bool {
	query = trim(query)
	return query == "" || slices.ContainsFunc(rows, func(r McpRow) bool {
		return Matches(query, r.Name) || Matches(query, r.Source) || Matches(query, r.Agent)
	})
}

// McpRow is one agent's copy of an MCP server, as searched.
type McpRow struct {
	Name   string `json:"name"`
	Source string `json:"source,omitzero"`
	Agent  string `json:"agent,omitzero"`
}
