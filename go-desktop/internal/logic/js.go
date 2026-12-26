// Package logic is everything behind the screens that is not drawing: the Go
// form of crates/desktop/src/lib and of the rules its hooks carry.
// testdata/vectors.golden holds the answers of the TypeScript itself.
package logic

// The few places where Go and JavaScript disagree about the same words.

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// compare orders strings as localeCompare does.
func compare(a, b string) int {
	// A collator keeps buffers, so it is not shared between goroutines.
	return collate.New(language.Und).CompareString(a, b)
}

// compareUnits orders strings as JavaScript's default sort does, by UTF-16 unit.
func compareUnits(a, b string) int {
	return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
}

func sortLocale(s []string) { slices.SortStableFunc(s, compare) }

func isSpace(r rune) bool { return r != 0x85 && (unicode.IsSpace(r) || r == 0xFEFF) }

// trim is String.prototype.trim.
func trim(s string) string { return strings.TrimFunc(s, isSpace) }

// union is [...new Set([...a, ...b])].
func union(lists ...[]string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, list := range lists {
		for _, v := range list {
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

func filter[T any](list []T, keep func(T) bool) []T {
	out := []T{}
	for _, v := range list {
		if keep(v) {
			out = append(out, v)
		}
	}
	return out
}

func mapped[T, U any](list []T, fn func(T) U) []U {
	out := make([]U, len(list))
	for i, v := range list {
		out[i] = fn(v)
	}
	return out
}

var decimal = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?$`)

// number is Number(s).
func number(s string) float64 {
	s = trim(s)
	switch {
	case s == "":
		return 0
	case s == "Infinity" || s == "+Infinity":
		return math.Inf(1)
	case s == "-Infinity":
		return math.Inf(-1)
	case decimal.MatchString(s):
		v, _ := strconv.ParseFloat(s, 64) // out of range is ±Inf, as in JS
		return v
	}
	if len(s) > 2 && s[0] == '0' {
		if base := map[byte]int{'x': 16, 'o': 8, 'b': 2}[s[1]|0x20]; base != 0 {
			if v, err := strconv.ParseUint(s[2:], base, 64); err == nil {
				return float64(v)
			}
		}
	}
	return math.NaN()
}
