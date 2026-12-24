package codec

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
)

var errLZMAEOF = errors.New("unexpected end of LZMA input")

const lzmaDistance = "dist overflow"

type lzmaProb = uint16

type lzmaLength struct {
	choice   [2]lzmaProb
	low, mid [16][8]lzmaProb
	high     [256]lzmaProb
}

// lzmaDecoder is the LZMA state with its range decoder. Reads past the end of in
// yield ones, and pos keeps counting them.
type lzmaDecoder struct {
	in     []byte
	pos    int
	rng    uint32
	code   uint32
	short  error // returned once the input ran out; nil to go on with ones
	window int   // dictionary size
	base   int   // where the dictionary starts in the output

	out     []byte
	pending int // rest of a match that did not fit

	openEnded bool // whether an end marker is allowed
	ended     bool

	lc, lp, pb uint
	state      int
	reps       [4]int32
	literals   [][0x300]lzmaProb
	probs      lzmaProbs
}

type lzmaProbs struct {
	isMatch, isRep0Long           [12][16]lzmaProb
	isRep, isRep0, isRep1, isRep2 [12]lzmaProb
	slots                         [4][64]lzmaProb
	special                       [124]lzmaProb
	align                         [16]lzmaProb
	match, rep                    lzmaLength
}

func newLZMA(props byte) *lzmaDecoder {
	d := &lzmaDecoder{lc: uint(props % 9), lp: uint(props / 9 % 5), pb: uint(props / 45)}
	d.literals = make([][0x300]lzmaProb, 1<<(d.lc+d.lp))
	d.reset()
	return d
}

func fillProbs(lists ...[]lzmaProb) {
	for _, list := range lists {
		for i := range list {
			list[i] = 1024
		}
	}
}

func (d *lzmaDecoder) reset() {
	d.state, d.reps = 0, [4]int32{}
	p := &d.probs
	fillProbs(p.isRep[:], p.isRep0[:], p.isRep1[:], p.isRep2[:], p.special[:], p.align[:])
	for i := range p.isMatch {
		fillProbs(p.isMatch[i][:], p.isRep0Long[i][:])
	}
	for i := range p.slots {
		fillProbs(p.slots[i][:])
	}
	for _, l := range []*lzmaLength{&p.match, &p.rep} {
		fillProbs(l.choice[:], l.high[:])
		for i := range l.low {
			fillProbs(l.low[i][:], l.mid[i][:])
		}
	}
	for i := range d.literals {
		fillProbs(d.literals[i][:])
	}
}

func (d *lzmaDecoder) normalize() {
	if d.rng >= 1<<24 {
		return
	}
	b := byte(1)
	if d.pos < len(d.in) {
		b = d.in[d.pos]
	} else if d.short != nil {
		panic(fail{d.short})
	}
	d.pos++
	d.code = d.code<<8 | uint32(b)
	d.rng <<= 8
}

func (d *lzmaDecoder) bit(p *lzmaProb) int {
	d.normalize()
	bound := d.rng >> 11 * uint32(*p)
	if d.code < bound {
		d.rng = bound
		*p += (2048 - *p) >> 5
		return 0
	}
	d.rng -= bound
	d.code -= bound
	*p -= *p >> 5
	return 1
}

func (d *lzmaDecoder) tree(probs []lzmaProb) int {
	s := 1
	for s < len(probs) {
		s = s<<1 | d.bit(&probs[s])
	}
	return s - len(probs)
}

func (d *lzmaDecoder) reverseTree(probs []lzmaProb) int32 {
	s, v := 1, 0
	for i := 0; s < len(probs); i++ {
		b := d.bit(&probs[s])
		s = s<<1 | b
		v |= b << i
	}
	return int32(v)
}

func (d *lzmaDecoder) direct(n int) int32 {
	var v uint32
	for range n {
		// Rust reads these bits of a chunk in assembly, which repeats the last
		// byte of the input past its end and does not count the excess.
		if d.rng < 1<<24 && d.short == nil && d.pos >= len(d.in) {
			d.code = d.code<<8 | uint32(d.in[len(d.in)-1])
			d.rng <<= 8
			d.pos = len(d.in)
		}
		d.normalize()
		d.rng >>= 1
		t := (d.code - d.rng) >> 31
		d.code -= d.rng & (t - 1)
		v = v<<1 | (1 - t)
	}
	return int32(v)
}

func (d *lzmaDecoder) length(l *lzmaLength, pos int) int {
	if d.bit(&l.choice[0]) == 0 {
		return 2 + d.tree(l.low[pos][:])
	}
	if d.bit(&l.choice[1]) == 0 {
		return 10 + d.tree(l.mid[pos][:])
	}
	return 18 + d.tree(l.high[:])
}

// after picks the state that follows a match, depending on what came before it.
func (d *lzmaDecoder) after(literal, other int) {
	if d.state < 7 {
		d.state = literal
	} else {
		d.state = other
	}
}

// decode extends out to size bytes and then leaves the range normalized.
func (d *lzmaDecoder) decode(size int) {
	if d.pending > 0 {
		d.copy(size, d.pending)
	}
	p := &d.probs
	for len(d.out) < size && !d.ended {
		at := len(d.out) - d.base
		pos := at & (1<<d.pb - 1)
		switch {
		case d.bit(&p.isMatch[d.state][pos]) == 0:
			d.out = append(d.out, d.literal(at))
		case d.bit(&p.isRep[d.state]) == 0:
			d.copy(size, d.match(pos))
		default:
			d.copy(size, d.repMatch(pos))
		}
	}
	d.normalize()
}

func (d *lzmaDecoder) literal(at int) byte {
	out := d.out
	previous := 0
	if at > 0 {
		previous = int(out[len(out)-1])
	}
	probs := &d.literals[previous>>(8-d.lc)+at&(1<<d.lp-1)<<d.lc]
	s := 1
	if d.state >= 7 {
		match, offset := int(out[len(out)-1-int(d.reps[0])]), 0x100
		for s < 0x100 {
			match <<= 1
			m := match & offset
			b := d.bit(&probs[offset+m+s])
			s = s<<1 | b
			offset &= -b ^ ^m
		}
	} else {
		for s < 0x100 {
			s = s<<1 | d.bit(&probs[s])
		}
	}
	switch {
	case d.state <= 3:
		d.state = 0
	case d.state <= 9:
		d.state -= 3
	default:
		d.state -= 6
	}
	return byte(s)
}

func (d *lzmaDecoder) match(pos int) int {
	d.after(7, 10)
	copy(d.reps[1:], d.reps[:3])
	n := d.length(&d.probs.match, pos)
	slot := d.tree(d.probs.slots[min(n-2, 3)][:])
	if slot < 4 {
		d.reps[0] = int32(slot)
		return n
	}
	limit := slot>>1 - 1
	dist := int32(2|slot&1) << limit
	if slot < 14 {
		// The reverse trees of slots 4 to 13 lie back to back.
		start := [10]int{0, 2, 4, 8, 12, 20, 28, 44, 60, 92}[slot-4]
		dist |= d.reverseTree(d.probs.special[start : start+1<<limit])
	} else {
		dist |= d.direct(limit-4) << 4
		dist |= d.reverseTree(d.probs.align[:])
	}
	d.reps[0] = dist
	return n
}

func (d *lzmaDecoder) repMatch(pos int) int {
	p := &d.probs
	if d.bit(&p.isRep0[d.state]) == 0 {
		if d.bit(&p.isRep0Long[d.state][pos]) == 0 {
			d.after(9, 11)
			return 1
		}
	} else {
		i := 1
		if d.bit(&p.isRep1[d.state]) == 1 {
			i = 2 + d.bit(&p.isRep2[d.state])
		}
		dist := d.reps[i]
		copy(d.reps[1:i+1], d.reps[:i])
		d.reps[0] = dist
	}
	d.after(8, 11)
	return d.length(&p.rep, pos)
}

// copy appends a match of n bytes, keeping what exceeds size for the next call.
func (d *lzmaDecoder) copy(size, n int) {
	dist := int(d.reps[0])
	if d.ended = d.openEnded && dist == -1; d.ended {
		return
	}
	if dist < 0 || dist >= min(len(d.out)-d.base, d.window) {
		throw(lzmaDistance)
	}
	now := min(n, size-len(d.out))
	d.pending = n - now
	d.out = repeat(d.out, dist+1, now)
}

// ioError words an error the zip crate met while it set a decoder up; the ones
// of its own making already say what they are.
func ioError(err *error) {
	if *err != nil && !strings.HasPrefix((*err).Error(), invalidZip) {
		*err = fmt.Errorf("i/o error: %w", *err)
	}
}

const invalidZip = "invalid Zip archive: "

// LZMA decodes zip method 14. The entry's declared size bounds the output; it
// may be the unknown MaxUint64, and only then is an end marker accepted.
func LZMA(data []byte, size uint64) (out []byte, err error) {
	d, err := newZipLZMA(data, size)
	if err != nil {
		return nil, err
	}
	defer catch(&err, lzmaDistance)
	d.decode(int(min(size, math.MaxInt)))
	if d.pending > 0 {
		throw("end reached but not decoder finished")
	}
	return d.out, nil
}

func newZipLZMA(data []byte, size uint64) (d *lzmaDecoder, err error) {
	defer ioError(&err)
	defer catch(&err, lzmaDistance)
	in := &input{data: data}
	if le.Uint16(in.take(4)[2:]) != 5 {
		// The released binary prints the placeholder, not the size.
		throw(invalidZip + "unexpected LZMA properties size of {properties_size}")
	}
	props := in.byte()
	dictionary := le.Uint32(in.take(4))
	if props > 224 {
		throw("invalid props byte")
	}
	if dictionary > math.MaxUint32-15 {
		throw("dict size too large")
	}
	d = newLZMA(props)
	window := func(n uint32) int { return (int(max(n, 4096)) + 15) &^ 15 }
	d.window = window(dictionary)
	if uint64(d.window) > size {
		d.window = window(uint32(size))
	}
	d.openEnded = size == math.MaxUint64
	d.short = errLZMAEOF
	rest := data[in.pos:]
	switch {
	case len(rest) > 0 && rest[0] != 0:
		throw("range decoder first byte is not zero")
	case len(rest) < 5:
		panic(fail{errLZMAEOF})
	}
	d.start(rest)
	return d, nil
}

// start sets the range decoder up on the bytes of a stream or chunk.
func (d *lzmaDecoder) start(data []byte) {
	d.in, d.pos = data, 5
	d.code, d.rng = binary.BigEndian.Uint32(data[1:]), math.MaxUint32
}
