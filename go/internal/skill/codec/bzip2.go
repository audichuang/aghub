package codec

import (
	"errors"
	"math/bits"
)

var errBzip2EOF = errors.New("decompression not finished but EOF reached")

const (
	bzMagic = "bzip2: bz2 header missing"
	bzData  = "bzip2: invalid data"

	bzMaxSelectors = 18002
	bzMaxCodeLen   = 23
)

// bzip2Decoder follows libbz2-rs-sys. The tables live as long as the stream, as
// they do there: a damaged block can index entries a former block left behind.
type bzip2Decoder struct {
	in   []byte
	pos  int
	buf  uint64
	live uint

	size      int
	toUnseq   [256]byte
	limit     [6][258]int32
	base      [6][258]int32
	perm      [6][258]uint16
	minLen    [6]int
	selectors []byte
	tt        []uint32
}

// Bzip2 decodes a single bzip2 stream; what follows it is ignored.
func Bzip2(data []byte, max int) (out []byte, err error) {
	defer func() {
		if err == errBzip2EOF && len(out) > max {
			err = nil
		}
	}()
	defer catch(&err, bzData)
	d := &bzip2Decoder{in: data}
	for _, c := range []byte("BZh") {
		if byte(d.bits(8)) != c {
			throw(bzMagic)
		}
	}
	level := d.bits(8)
	if level < '1' || level > '9' {
		throw(bzMagic)
	}
	d.size = int(level-'0') * 100000
	d.tt = make([]uint32, d.size)

	var combined uint32
	for {
		var rest []byte
		block := false
		switch d.bits(8) {
		case 0x17:
			rest = []byte{0x72, 0x45, 0x38, 0x50, 0x90}
		case 0x31:
			block, rest = true, []byte{0x41, 0x59, 0x26, 0x53, 0x59}
		default:
			throw(bzData)
		}
		for _, c := range rest {
			if byte(d.bits(8)) != c {
				throw(bzData)
			}
		}
		stored := uint32(d.bits(8)<<24 | d.bits(8)<<16 | d.bits(8)<<8 | d.bits(8))
		if !block {
			if stored != combined {
				throw(bzData)
			}
			return out, nil
		}
		start := len(out)
		var ok bool
		out, ok = d.block(out)
		// The byte that exceeds the limit comes with whatever the Rust decoder
		// finds before it needs room for another one.
		if len(out) > max+1 {
			return out, nil
		}
		if !ok {
			throw(bzData)
		}
		crc := ^uint32(0)
		for _, b := range out[start:] {
			crc = crc<<8 ^ bzCRC[byte(crc>>24)^b]
		}
		if ^crc != stored {
			throw(bzData)
		}
		combined = bits.RotateLeft32(combined, 1) ^ stored
	}
}

func (d *bzip2Decoder) bits(n uint) int {
	for d.live < n {
		if d.pos == len(d.in) {
			panic(fail{errBzip2EOF})
		}
		d.buf = d.buf<<8 | uint64(d.in[d.pos])
		d.pos++
		d.live += 8
	}
	d.live -= n
	return int(d.buf >> d.live & (1<<n - 1))
}

// block reads one block after its checksum and appends its text; false means
// the run-length stage found it damaged.
func (d *bzip2Decoder) block(out []byte) ([]byte, bool) {
	randomised := d.bits(1) == 1
	origin := d.bits(24)
	if origin > 10+d.size {
		throw(bzData)
	}

	var used16 [16]bool
	for i := range used16 {
		used16[i] = d.bits(1) == 1
	}
	inUse := 0
	for i, used := range used16 {
		for j := 0; used && j < 16; j++ {
			if d.bits(1) == 1 {
				d.toUnseq[inUse] = byte(i*16 + j)
				inUse++
			}
		}
	}
	if inUse == 0 {
		throw(bzData)
	}
	alpha := inUse + 2

	groups := d.bits(3)
	if groups < 2 || groups > 6 {
		throw(bzData)
	}
	count := d.bits(15)
	if count < 1 {
		throw(bzData)
	}
	d.selectors = d.selectors[:0]
	order := []byte{0, 1, 2, 3, 4, 5}
	for range count {
		j := 0
		for d.bits(1) == 1 {
			if j++; j >= groups {
				throw(bzData)
			}
		}
		// Surplus selectors are read but dropped.
		if len(d.selectors) < bzMaxSelectors {
			d.selectors = append(d.selectors, toFront(order, j))
		}
	}

	var lengths [6][258]byte
	for t := range groups {
		curr := d.bits(5)
		for i := range alpha {
			for {
				if curr < 1 || curr > 20 {
					throw(bzData)
				}
				if d.bits(1) == 0 {
					break
				}
				curr += 1 - 2*d.bits(1)
			}
			lengths[t][i] = byte(curr)
		}
	}
	for t := range groups {
		d.tables(t, lengths[t][:alpha])
	}

	n, frequencies := d.symbols(inUse)
	if origin >= n {
		throw(bzData)
	}
	var next [256]int
	sum := 0
	for i, f := range frequencies {
		next[i] = sum
		sum += f
	}
	for i := range n {
		b := byte(d.tt[i])
		d.tt[next[b]] |= uint32(i) << 8
		next[b]++
	}
	return d.unrun(out, n, d.tt[origin]>>8, randomised)
}

func (d *bzip2Decoder) tables(t int, lengths []byte) {
	limit, base, perm := &d.limit[t], &d.base[t], &d.perm[t]
	low, high := 32, 0
	for _, l := range lengths {
		low, high = min(low, int(l)), max(high, int(l))
	}
	d.minLen[t] = low
	at := 0
	for i := low; i <= high; i++ {
		for j, l := range lengths {
			if int(l) == i {
				perm[at] = uint16(j)
				at++
			}
		}
	}
	clear(base[:bzMaxCodeLen])
	for _, l := range lengths {
		base[l+1]++
	}
	for i := 1; i < bzMaxCodeLen; i++ {
		base[i] += base[i-1]
	}
	clear(limit[:bzMaxCodeLen])
	code := int32(0)
	for i := low; i <= high; i++ {
		code += base[i+1] - base[i]
		limit[i] = code - 1
		code <<= 1
	}
	for i := low; i < high; i++ {
		base[i+1] = 2*(limit[i]+1) - base[i+1]
	}
}

// symbols undoes the Huffman, run and move-to-front coding into tt.
func (d *bzip2Decoder) symbols(inUse int) (n int, frequencies [256]int) {
	var mtf [256]byte
	for i := range mtf {
		mtf[i] = byte(i)
	}
	group, left := -1, 0
	symbol := func() int {
		if left == 0 {
			if group++; group >= len(d.selectors) {
				throw(bzData)
			}
			left = 50
		}
		left--
		t := d.selectors[group]
		size := d.minLen[t]
		code := int32(d.bits(uint(size)))
		for {
			if size > 20 {
				throw(bzData)
			}
			if code <= d.limit[t][size] {
				i := code - d.base[t][size]
				if i < 0 || i >= 258 {
					throw(bzData)
				}
				return int(d.perm[t][i])
			}
			size++
			code = code<<1 | int32(d.bits(1))
		}
	}

	s := symbol()
	for s != inUse+1 {
		if s <= 1 {
			run := 0
			for shift := 0; s <= 1; shift++ {
				if shift >= 21 {
					throw(bzData)
				}
				run += (s + 1) << shift
				s = symbol()
			}
			b := d.toUnseq[mtf[0]]
			frequencies[b] += run
			if n+run > len(d.tt) {
				throw(bzData)
			}
			for i := range run {
				d.tt[n+i] = uint32(b)
			}
			n += run
			continue
		}
		if n >= d.size {
			throw(bzData)
		}
		b := d.toUnseq[toFront(mtf[:], s-1)]
		frequencies[b]++
		d.tt[n] = uint32(b)
		n++
		s = symbol()
	}
	return n, frequencies
}

func toFront(list []byte, i int) byte {
	b := list[i]
	copy(list[1:i+1], list[:i])
	list[0] = b
	return b
}

// unrun walks the Burrows-Wheeler chain and expands the outer runs.
func (d *bzip2Decoder) unrun(out []byte, n int, at uint32, randomised bool) ([]byte, bool) {
	wait, turn := 0, 0
	used := 0
	get := func() byte {
		if int(at) >= len(d.tt) {
			throw(bzData)
		}
		v := d.tt[at]
		at = v >> 8
		used++
		b := byte(v)
		if randomised {
			if wait == 0 {
				wait = int(bzRandom[turn])
				turn = (turn + 1) % len(bzRandom)
			}
			if wait--; wait == 1 {
				b ^= 1
			}
		}
		return b
	}
	emit := func(b byte, count int) {
		for range count {
			out = append(out, b)
		}
	}

	current := get()
next:
	for used != n+1 {
		if used > n+1 {
			return out, false
		}
		b := current
		for run := 1; run < 4; run++ {
			current = get()
			if used == n+1 || current != b {
				emit(b, run)
				continue next
			}
		}
		emit(b, int(get())+4)
		current = get()
	}
	return out, true
}

var bzCRC = func() (table [256]uint32) {
	for i := range table {
		crc := uint32(i) << 24
		for range 8 {
			if crc>>31 == 1 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
		table[i] = crc
	}
	return table
}()

// bzRandom is the table of the long-retired block randomisation.
var bzRandom = [512]uint16{
	619, 720, 127, 481, 931, 816, 813, 233, 566, 247, 985, 724, 205, 454, 863, 491, 741, 242, 949,
	214, 733, 859, 335, 708, 621, 574, 73, 654, 730, 472, 419, 436, 278, 496, 867, 210, 399, 680,
	480, 51, 878, 465, 811, 169, 869, 675, 611, 697, 867, 561, 862, 687, 507, 283, 482, 129, 807,
	591, 733, 623, 150, 238, 59, 379, 684, 877, 625, 169, 643, 105, 170, 607, 520, 932, 727, 476,
	693, 425, 174, 647, 73, 122, 335, 530, 442, 853, 695, 249, 445, 515, 909, 545, 703, 919, 874,
	474, 882, 500, 594, 612, 641, 801, 220, 162, 819, 984, 589, 513, 495, 799, 161, 604, 958, 533,
	221, 400, 386, 867, 600, 782, 382, 596, 414, 171, 516, 375, 682, 485, 911, 276, 98, 553, 163,
	354, 666, 933, 424, 341, 533, 870, 227, 730, 475, 186, 263, 647, 537, 686, 600, 224, 469, 68,
	770, 919, 190, 373, 294, 822, 808, 206, 184, 943, 795, 384, 383, 461, 404, 758, 839, 887, 715,
	67, 618, 276, 204, 918, 873, 777, 604, 560, 951, 160, 578, 722, 79, 804, 96, 409, 713, 940,
	652, 934, 970, 447, 318, 353, 859, 672, 112, 785, 645, 863, 803, 350, 139, 93, 354, 99, 820,
	908, 609, 772, 154, 274, 580, 184, 79, 626, 630, 742, 653, 282, 762, 623, 680, 81, 927, 626,
	789, 125, 411, 521, 938, 300, 821, 78, 343, 175, 128, 250, 170, 774, 972, 275, 999, 639, 495,
	78, 352, 126, 857, 956, 358, 619, 580, 124, 737, 594, 701, 612, 669, 112, 134, 694, 363, 992,
	809, 743, 168, 974, 944, 375, 748, 52, 600, 747, 642, 182, 862, 81, 344, 805, 988, 739, 511,
	655, 814, 334, 249, 515, 897, 955, 664, 981, 649, 113, 974, 459, 893, 228, 433, 837, 553, 268,
	926, 240, 102, 654, 459, 51, 686, 754, 806, 760, 493, 403, 415, 394, 687, 700, 946, 670, 656,
	610, 738, 392, 760, 799, 887, 653, 978, 321, 576, 617, 626, 502, 894, 679, 243, 440, 680, 879,
	194, 572, 640, 724, 926, 56, 204, 700, 707, 151, 457, 449, 797, 195, 791, 558, 945, 679, 297,
	59, 87, 824, 713, 663, 412, 693, 342, 606, 134, 108, 571, 364, 631, 212, 174, 643, 304, 329,
	343, 97, 430, 751, 497, 314, 983, 374, 822, 928, 140, 206, 73, 263, 980, 736, 876, 478, 430,
	305, 170, 514, 364, 692, 829, 82, 855, 953, 676, 246, 369, 970, 294, 750, 807, 827, 150, 790,
	288, 923, 804, 378, 215, 828, 592, 281, 565, 555, 710, 82, 896, 831, 547, 261, 524, 462, 293,
	465, 502, 56, 661, 821, 976, 991, 658, 869, 905, 758, 745, 193, 768, 550, 608, 933, 378, 286,
	215, 979, 792, 961, 61, 688, 793, 644, 986, 403, 106, 366, 905, 644, 372, 567, 466, 434, 645,
	210, 389, 550, 919, 135, 780, 773, 635, 389, 707, 100, 626, 958, 165, 504, 920, 176, 193, 713,
	857, 265, 203, 50, 668, 108, 645, 990, 626, 197, 510, 357, 358, 850, 858, 364, 936, 638,
}
