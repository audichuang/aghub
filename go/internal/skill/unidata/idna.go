package unidata

import (
	_ "embed"
	"strconv"
	"strings"
	"sync"
)

//go:embed data/idna.txt
var idnaData string

//go:embed data/idnamap.txt
var idnaMapData string

var idnaProps = sync.OnceValue(func() map[string][]span { return parseSpans(idnaData) })

var idnaMap = sync.OnceValue(func() map[rune]string {
	out := map[rune]string{}
	for line := range strings.Lines(idnaMapData) {
		var runes []rune
		for _, f := range strings.Fields(line) {
			v, _ := strconv.ParseUint(f, 16, 32)
			runes = append(runes, rune(v))
		}
		out[runes[0]] = string(runes[1:])
	}
	return out
})

func idnaProp(name string, r rune) int32 {
	v, _ := find(idnaProps()[name], r)
	return v
}

// IDNAValid reports whether UTS #46 keeps r as it is.
func IDNAValid(r rune) bool { return idnaProp("idna_valid", r) != 0 }

// IDNAMap is what UTS #46 turns r into, "" for an ignored code point; ok is
// false for a disallowed one.
func IDNAMap(r rune) (mapped string, ok bool) {
	if IDNAValid(r) {
		return string(r), true
	}
	mapped, ok = idnaMap()[r]
	return mapped, ok
}

// BidiClass is the Bidi_Class of a code point IDNA allows.
type BidiClass int32

// The classes in data/idna.txt.
const (
	BidiL BidiClass = iota
	BidiR
	BidiAL
	BidiAN
	BidiEN
	BidiES
	BidiCS
	BidiET
	BidiON
	BidiBN
	BidiNSM
)

// Bidi returns the Bidi_Class of r.
func Bidi(r rune) BidiClass { return BidiClass(idnaProp("bidi", r)) }

// JoiningType is the Joining_Type of a code point IDNA allows.
type JoiningType int32

// The types in data/idna.txt.
const (
	JoinNone JoiningType = iota
	JoinLeft
	JoinDual
	JoinRight
	JoinTransparent
	JoinCausing
)

// Joining returns the Joining_Type of r.
func Joining(r rune) JoiningType { return JoiningType(idnaProp("joining", r)) }

// IsMark reports whether r has General_Category M.
func IsMark(r rune) bool { return idnaProp("mark", r) != 0 }

// IsVirama reports whether r has canonical combining class 9.
func IsVirama(r rune) bool { return combiningClass(uint32(r)) == 9 }
