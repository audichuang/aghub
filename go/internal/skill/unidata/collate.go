package unidata

import (
	"cmp"
	"strings"
)

// Compare orders two valid UTF-8 strings as feruca's
// Collator::new(Cldr(Root), shifting=false, tiebreak=true) does, which is what
// JS localeCompare does for npx `skills`.
func Compare(a, b string) int {
	if a == b {
		return 0
	}
	load()
	x, y := elements(codePoints(a)), elements(codePoints(b))
	for level := range 3 {
		if c := compareLevel(x, y, level); c != 0 {
			return c
		}
	}
	return strings.Compare(a, b)
}

func weight(w uint32, level int) uint16 {
	switch level {
	case 0:
		return uint16(w >> 16)
	case 1:
		return uint16(w & 0x1FF)
	default:
		return uint16(w >> 9 & 0x3F)
	}
}

// compareLevel compares the non-zero weights of one level; a list that runs out
// first is smaller.
func compareLevel(a, b []uint32, level int) int {
	next := func(s *[]uint32) uint16 {
		for len(*s) > 0 {
			w := weight((*s)[0], level)
			*s = (*s)[1:]
			if w != 0 {
				return w
			}
		}
		return 0
	}
	for {
		x, y := next(&a), next(&b)
		if x != y {
			return cmp.Compare(x, y)
		}
		if x == 0 {
			return 0
		}
	}
}

// codePoints decodes s, normalizing to NFD only when the input is not already
// in FCD form (feruca's rule).
func codePoints(s string) []uint32 {
	out := make([]uint32, 0, len(s))
	for _, r := range s {
		out = append(out, uint32(r))
	}
	if isFCD(out) {
		return out
	}
	nfd := make([]uint32, 0, len(out))
	for _, c := range out {
		if c >= hangulFirst && c <= hangulLast {
			nfd = decomposeHangul(nfd, c)
		} else if d := canonical(c); c >= 0xC0 && d != nil {
			nfd = append(nfd, d...)
		} else {
			nfd = append(nfd, c)
		}
	}
	reorder(nfd, ccc)
	return nfd
}

func isFCD(cps []uint32) bool {
	var prevTrail uint8
	for _, c := range cps {
		if c < 0xC0 {
			prevTrail = 0
			continue
		}
		if c == 0x0F81 || (c >= hangulFirst && c <= hangulLast) {
			return false
		}
		var lead, trail uint8
		var v uint16
		if page := tables.fcd.pageIndex[c>>8]; page != emptyPage {
			v = tables.fcd.pages[int(page)*256+int(c&0xFF)]
		}
		if v != 0 {
			lead, trail = uint8(v>>8), uint8(v)
		} else {
			lead = ccc(c)
			trail = lead
		}
		if lead != 0 && lead < prevTrail {
			return false
		}
		prevTrail = trail
	}
	return true
}

const (
	entryMissing     = 0
	entryContraction = 2
)

func (t *collation) entry(cp uint32) uint64 {
	return t.entries[int(t.pageIndex[cp>>8])<<8+int(cp&0xFF)]
}

func (t *collation) row(e uint64) []uint32 {
	n, start := int(e>>2&0xFFFF), int(e>>18&0xFFFFFFFF)
	return t.weights[start : start+n]
}

func (t *collation) findEdge(first uint32, n uint16, cp uint32) *edge {
	for i := first; i < first+uint32(n); i++ {
		if t.edges[i].codePoint == cp {
			return &t.edges[i]
		}
	}
	return nil
}

// contract looks up the contraction entry e followed by rest (1 or 2 more
// code points).
func (t *collation) contract(e uint64, rest ...uint32) []uint32 {
	if e&3 != entryContraction {
		return nil
	}
	m := t.metas[e>>50]
	first, n := m.firstEdge, m.edgeLen
	var found *edge
	for _, cp := range rest {
		if found = t.findEdge(first, n, cp); found == nil {
			return nil
		}
		first, n = found.nextFirstEdge, found.nextEdgeLen
	}
	if found.weightLen == 0 {
		return nil
	}
	return t.weights[found.weightStart : found.weightStart+uint32(found.weightLen)]
}

// elements produces the collation elements of cps, consuming it (discontiguous
// contractions pull later marks out of the slice).
func elements(cps []uint32) []uint32 {
	t := &tables.cldr
	var out []uint32
	for pos := 0; pos < len(cps); {
		rest := cps[pos:]
		c := rest[0]
		// "l" and "L" start contractions, so they go through the table.
		if c < uint32(len(lowCLDR)) && c != 'l' && c != 'L' {
			out = append(out, lowCLDR[c])
			pos++
			continue
		}
		e := t.entry(c)
		longest := 1
		if e&3 == entryContraction {
			longest = int(t.metas[e>>50].maxLen)
		}
		if longest == 1 {
			if e&3 == entryMissing {
				a, b := implicit(c)
				out = append(out, a, b)
			} else {
				out = append(out, t.row(e)...)
			}
			pos++
			continue
		}
		if len(rest) == 1 {
			out = append(out, t.row(e)...)
			pos++
			continue
		}
		for n := min(len(rest), longest); n > 0; n-- {
			if n == 1 {
				if at, two, row := pulled(e, rest); row != nil {
					out = append(out, row...)
					from := pos + at
					if two {
						from--
					}
					cps = append(cps[:from], cps[pos+at+1:]...)
				} else {
					out = append(out, t.row(e)...)
				}
				pos++
				break
			}
			var row []uint32
			if n == 2 {
				row = t.contract(e, rest[1])
			} else {
				row = t.contract(e, rest[1], rest[2])
			}
			if row == nil {
				continue
			}
			// A two-code-point match may extend with a later combining mark.
			if n == 2 && len(rest) > 3 && ccc(rest[2]) > 0 && ccc(rest[3]) > ccc(rest[2]) {
				if longer := t.contract(e, rest[1], rest[3]); longer != nil {
					row = longer
					cps = append(cps[:pos+3], cps[pos+4:]...)
				}
			}
			out = append(out, row...)
			pos += n
			break
		}
	}
	return out
}

// pulled finds a discontiguous contraction of rest[0] with one or two later
// combining marks: the offset of the (last) mark, whether two were taken, and
// the weights.
func pulled(e uint64, rest []uint32) (int, bool, []uint32) {
	const matched = 1
	var at int
	switch d := len(rest) - matched; {
	case d >= 3:
		at = matched + 2
	case d == 2:
		at = matched + 1
	default:
		at = matched
	}
	two := at-matched == 2
	t := &tables.cldr
	for at > matched {
		ordered, highest := true, uint8(0)
		for _, c := range rest[matched : at+1] {
			class := ccc(c)
			if class == 0 || class <= highest {
				ordered = false
				break
			}
			highest = class
		}
		if !ordered {
			two = false
			at--
			continue
		}
		var row []uint32
		if two {
			row = t.contract(e, rest[at-1], rest[at])
		} else {
			row = t.contract(e, rest[at])
		}
		if row != nil {
			return at, two, row
		}
		if two {
			two = false
		} else {
			at--
		}
	}
	return 0, false, nil
}

// implicit returns the two elements of a code point the table does not list
// (UCA 18 Table 16).
func implicit(cp uint32) (uint32, uint32) {
	var a, b uint32
	in := func(lo, hi uint32) bool { return cp >= lo && cp <= hi }
	switch {
	case in(0x17000, 0x187FF), in(0x18D00, 0x18D20):
		a, b = 0xFB00, cp-0x17000
	case in(0x18800, 0x18AFF), in(0x18D80, 0x18DF2):
		a, b = 0xFB01, cp-0x18800
	case in(0x1B170, 0x1B2FB):
		a, b = 0xFB02, cp-0x1B170
	case in(0x18B00, 0x18CDA), cp == 0x18CFF:
		a, b = 0xFB03, cp-0x18B00
	case in(0x18E00, 0x19191), in(0x191A0, 0x191D2):
		a, b = 0xFB04, cp-0x18E00
	case in(0x3D000, 0x3FC3F):
		a, b = 0xFB05, cp-0x3D000
	case in(0x4E00, 0x9FFF), in(0xFA0E, 0xFA0F), cp == 0xFA11, in(0xFA13, 0xFA14),
		cp == 0xFA1F, cp == 0xFA21, in(0xFA23, 0xFA24), in(0xFA27, 0xFA29):
		a, b = 0xFB40+cp>>15, cp&0x7FFF
	case in(0x3400, 0x4DBF), in(0x20000, 0x2A6DF), in(0x2A700, 0x2B81E), in(0x2B820, 0x2CEAD),
		in(0x2CEB0, 0x2EBE0), in(0x2EBF0, 0x2EE5D), in(0x30000, 0x3134A), in(0x31350, 0x33479):
		a, b = 0xFB80+cp>>15, cp&0x7FFF
	default:
		a, b = 0xFBC0+cp>>15, cp&0x7FFF
	}
	// packed as primary(16) | tertiary(7)<<9 | secondary(9)
	return a<<16 | 2<<9 | 32, (b | 0x8000) << 16
}
