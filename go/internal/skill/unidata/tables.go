// Package unidata holds the Unicode behaviour the Rust build gets from its
// crates and the Go standard library lacks: feruca's collation, NFD/NFKC and
// Rust's lowercasing.
package unidata

import (
	_ "embed"
	"encoding/binary"
	"sync"
)

//go:embed data/cldr_root
var cldrData []byte

//go:embed data/decomp
var decompData []byte

//go:embed data/fcd
var fcdData []byte

//go:embed data/ccc
var cccData []byte

// postcard: every integer wider than a byte is a LEB128 varint, and a vector is
// a varint length followed by its elements.
type reader struct{ b []byte }

func (r *reader) uint() uint64 {
	v, n := binary.Uvarint(r.b)
	r.b = r.b[n:]
	return v
}

func vec[T any](r *reader, item func() T) []T {
	out := make([]T, r.uint())
	for i := range out {
		out[i] = item()
	}
	return out
}

type contraction struct {
	firstEdge uint32
	edgeLen   uint16
	maxLen    uint8
}

type edge struct {
	codePoint, nextFirstEdge, weightStart uint32
	nextEdgeLen, weightLen                uint16
}

type collation struct {
	pageIndex []uint16
	entries   []uint64
	metas     []contraction
	edges     []edge
	weights   []uint32
}

type paged struct {
	pageIndex []uint16
	entries   []uint64
	values    []uint32
}

var tables struct {
	sync.Once
	cldr   collation
	decomp paged
	fcd    struct{ pageIndex, pages []uint16 }
}

func load() {
	tables.Do(func() {
		r := &reader{cldrData}
		u16 := func() uint16 { return uint16(r.uint()) }
		u32 := func() uint32 { return uint32(r.uint()) }
		c := &tables.cldr
		c.pageIndex = vec(r, u16)
		c.entries = vec(r, r.uint)
		c.metas = vec(r, func() contraction {
			m := contraction{firstEdge: u32(), edgeLen: u16()}
			m.maxLen, r.b = r.b[0], r.b[1:]
			return m
		})
		c.edges = vec(r, func() edge {
			return edge{codePoint: u32(), nextFirstEdge: u32(), weightStart: u32(), nextEdgeLen: u16(), weightLen: u16()}
		})
		c.weights = vec(r, u32)

		r.b = decompData
		tables.decomp.pageIndex = vec(r, u16)
		tables.decomp.entries = vec(r, r.uint)
		tables.decomp.values = vec(r, u32)

		r.b = fcdData
		tables.fcd.pageIndex = vec(r, u16)
		tables.fcd.pages = vec(r, u16)
	})
}

const emptyPage = 0xFFFF

// ccc is the canonical combining class in feruca's Unicode version.
func ccc(cp uint32) uint8 {
	if cp > 125258 {
		return 0
	}
	const offsets = 490
	off := binary.LittleEndian.Uint16(cccData[(cp>>8)*2:])
	return cccData[offsets*2+int(off)+int(cp&255)]
}

// canonical returns the full canonical decomposition of cp, or nil.
func canonical(cp uint32) []uint32 {
	load()
	d := &tables.decomp
	page := d.pageIndex[cp>>8]
	if page == emptyPage {
		return nil
	}
	e := d.entries[int(page)<<8+int(cp&0xFF)]
	n, start := int(e&0xFFFF), int(e>>16)
	if n == 0 {
		return nil
	}
	return d.values[start : start+n]
}

const (
	hangulFirst = 0xAC00
	hangulLast  = 0xD7A3
	lBase       = 0x1100
	vBase       = 0x1161
	tBase       = 0x11A7
	vCount      = 21
	tCount      = 28
)

func decomposeHangul(out []uint32, s uint32) []uint32 {
	i := s - hangulFirst
	out = append(out, lBase+i/(vCount*tCount), vBase+i%(vCount*tCount)/tCount)
	if i%tCount != 0 {
		out = append(out, tBase+i%tCount)
	}
	return out
}

// reorder puts combining marks into canonical order (a stable sort by class
// inside each run of non-starters).
func reorder(cps []uint32, class func(uint32) uint8) {
	for i := 1; i < len(cps); i++ {
		for j := i; j > 0; j-- {
			a, b := class(cps[j-1]), class(cps[j])
			if b == 0 || a <= b {
				break
			}
			cps[j-1], cps[j] = cps[j], cps[j-1]
		}
	}
}
