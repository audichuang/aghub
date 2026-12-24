package unidata

import (
	_ "embed"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

//go:embed data/nfkd.txt
var nfkdData string

//go:embed data/compose.txt
var composeData string

var nfkc struct {
	sync.Once
	decompose map[uint32][]uint32
	compose   map[[2]uint32]uint32
}

func loadNFKC() {
	nfkc.Do(func() {
		hex := func(line string) []uint32 {
			var out []uint32
			for _, f := range strings.Fields(line) {
				v, _ := strconv.ParseUint(f, 16, 32)
				out = append(out, uint32(v))
			}
			return out
		}
		nfkc.decompose = map[uint32][]uint32{}
		for line := range strings.Lines(nfkdData) {
			v := hex(line)
			nfkc.decompose[v[0]] = v[1:]
		}
		nfkc.compose = map[[2]uint32]uint32{}
		for line := range strings.Lines(composeData) {
			v := hex(line)
			nfkc.compose[[2]uint32{v[0], v[1]}] = v[2]
		}
	})
}

func composite(a, b uint32) (uint32, bool) {
	if a >= lBase && a < lBase+19 && b >= vBase && b < vBase+vCount {
		return hangulFirst + ((a-lBase)*vCount+(b-vBase))*tCount, true
	}
	if a >= hangulFirst && a <= hangulLast && (a-hangulFirst)%tCount == 0 && b > tBase && b < tBase+tCount {
		return a + b - tBase, true
	}
	c, ok := nfkc.compose[[2]uint32{a, b}]
	return c, ok
}

// NFKC returns the compatibility composition of s.
func NFKC(s string) string {
	loadNFKC()
	var d []uint32
	for _, r := range s {
		c := uint32(r)
		if c >= hangulFirst && c <= hangulLast {
			d = decomposeHangul(d, c)
		} else if m, ok := nfkc.decompose[c]; ok {
			d = append(d, m...)
		} else {
			d = append(d, c)
		}
	}
	reorder(d)
	var out []rune
	starter, last := -1, -1 // last: class of the previous mark after the starter
	for _, c := range d {
		class := int(ccc(c))
		if starter >= 0 && (last == -1 || last < class) {
			if p, ok := composite(uint32(out[starter]), c); ok {
				out[starter] = rune(p)
				continue
			}
		}
		if class == 0 {
			starter, last = len(out), -1
		} else {
			last = class
		}
		out = append(out, rune(c))
	}
	return string(out)
}

// Lower is Rust's str::to_lowercase: unlike strings.ToLower it maps İ to two
// code points and a word-final Σ to ς.
func Lower(s string) string {
	if !strings.ContainsAny(s, "İΣ") {
		return strings.ToLower(s)
	}
	runes := []rune(s)
	cased := func(r rune) bool { return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) }
	ignorable := func(r rune) bool {
		return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk) || strings.ContainsRune("'.:\u00B7\u2019", r)
	}
	casedBeyond := func(i, step int) bool {
		for i += step; i >= 0 && i < len(runes); i += step {
			if !ignorable(runes[i]) {
				return cased(runes[i])
			}
		}
		return false
	}
	var b strings.Builder
	for i, r := range runes {
		switch {
		case r == 'İ':
			b.WriteString("i\u0307")
		case r == 'Σ' && casedBeyond(i, -1) && !casedBeyond(i, 1):
			b.WriteRune('ς')
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}
