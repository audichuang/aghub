package unidata

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// The Rust build's standard library is on Unicode 18, Go's unicode package on
// an older version, so the character properties it decides by come from here.
//
//go:embed data/props.txt
var propsData string

// span is every step-th code point of first..last.
type span struct {
	first, last, step rune
	value             int32
}

var props = sync.OnceValue(func() map[string][]span { return parseSpans(propsData) })

func parseSpans(data string) map[string][]span {
	out := map[string][]span{}
	for line := range strings.Lines(data) {
		var name string
		var s span
		if _, err := fmt.Sscanf(line, "%s %X %X %d %d", &name, &s.first, &s.last, &s.step, &s.value); err != nil {
			panic("unidata: property data: " + err.Error())
		}
		out[name] = append(out[name], s)
	}
	return out
}

func lookup(name string, r rune) (int32, bool) { return find(props()[name], r) }

func find(spans []span, r rune) (int32, bool) {
	i, _ := slices.BinarySearchFunc(spans, r, func(s span, r rune) int { return int(s.last - r) })
	if i == len(spans) || r < spans[i].first || (r-spans[i].first)%spans[i].step != 0 {
		return 0, false
	}
	return spans[i].value, true
}

func has(name string, r rune) bool {
	_, ok := lookup(name, r)
	return ok
}

// IsAlphanumeric is Rust's char::is_alphanumeric.
func IsAlphanumeric(r rune) bool { return has("alphanumeric", r) }

// NeedsEscape reports whether Rust's {:?} writes r as \u{...}; the characters
// with an escape of their own are the caller's.
func NeedsEscape(r rune) bool { return has("escape", r) }

func lowerRune(r rune) rune {
	delta, _ := lookup("lower", r)
	return r + delta
}

func combiningClass(c uint32) uint8 {
	class, _ := lookup("ccc", rune(c))
	return uint8(class)
}
