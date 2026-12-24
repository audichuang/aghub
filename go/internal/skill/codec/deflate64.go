package codec

const d64Invalid = "invalid deflate64"

var (
	d64LengthExtra = [29]uint{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 16}
	d64LengthBase  = [29]int{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 3}
	d64DistBase    = [32]int{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537,
		2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577, 32769, 49153}
	d64Order = [19]int{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}
)

// d64End leaves the decoder without an error: the Rust one takes input that ran
// out for a clean end.
func d64End() { panic(fail{}) }

type d64Reader struct {
	in   []byte
	buf  uint32
	live uint
}

func (r *d64Reader) fill(n uint) {
	for r.live < n && len(r.in) > 0 {
		r.buf |= uint32(r.in[0]) << r.live
		r.in = r.in[1:]
		r.live += 8
	}
}

func (r *d64Reader) bits(n uint) int {
	if r.fill(n); r.live < n {
		d64End()
	}
	v := r.buf & (1<<n - 1)
	r.buf >>= n
	r.live -= n
	return int(v)
}

// d64Tree maps the next bits of the input to symbol<<5|length, or, when it is
// negative, to a pair of nodes. Over- and undersubscribed codes are not refused
// as such, only the ones that collide or get used.
type d64Tree struct {
	table [512]int
	nodes [288 * 4]int
}

func newD64Tree(lengths []byte) *d64Tree {
	var count, next [17]int
	for _, l := range lengths {
		count[l]++
	}
	count[0] = 0
	code := 0
	for i := 1; i <= 16; i++ {
		code = (code + count[i-1]) << 1
		next[i] = code
	}
	t := &d64Tree{}
	free := 1
	for symbol, l := range lengths {
		if l == 0 {
			continue
		}
		length := int(l)
		start := 0
		for i, c := 0, next[length]; i < length; i++ {
			start |= c >> i & 1 << (length - 1 - i)
		}
		next[length]++
		entry := symbol<<5 | length
		if length <= 9 {
			if start >= 1<<length {
				throw(d64Invalid)
			}
			for ; start < len(t.table); start += 1 << length {
				t.table[start] = entry
			}
			continue
		}
		slot := &t.table[start&511]
		for bit := 9; bit < length; bit++ {
			if *slot == 0 {
				*slot = -free * 2
				free++
			}
			if *slot > 0 {
				throw(d64Invalid)
			}
			i := -*slot + start>>bit&1
			if i >= len(t.nodes) {
				throw(d64Invalid)
			}
			slot = &t.nodes[i]
		}
		*slot = entry
	}
	return t
}

func (r *d64Reader) symbol(t *d64Tree) int {
	if r.fill(16); r.live == 0 {
		d64End()
	}
	entry, rest := t.table[r.buf&511], r.buf>>9
	for entry < 0 {
		entry = t.nodes[-entry+int(rest&1)]
		rest >>= 1
	}
	length := uint(entry & 31)
	if length == 0 {
		throw(d64Invalid)
	}
	if length > r.live {
		d64End()
	}
	r.buf >>= length
	r.live -= length
	return entry >> 5
}

// Deflate64 decodes zip method 9.
func Deflate64(data []byte, max int) (out []byte, err error) {
	defer catch(&err, d64Invalid)
	r := &d64Reader{in: data}
	for final := false; !final && len(out) <= max; {
		final = r.bits(1) == 1
		var literals, distances *d64Tree
		switch r.bits(2) {
		case 0:
			r.bits(r.live % 8)
			size, check := r.bits(16), r.bits(16)
			if size^check != 0xffff {
				throw(d64Invalid)
			}
			for size > 0 && r.live > 0 {
				out = append(out, byte(r.bits(8)))
				size--
			}
			n := min(size, len(r.in))
			out = append(out, r.in[:n]...)
			if r.in = r.in[n:]; n < size {
				return out, nil
			}
			continue
		case 1:
			literals, distances = d64Fixed()
		case 2:
			literals, distances = r.trees()
		default:
			throw(d64Invalid)
		}
		for len(out) <= max {
			s := r.symbol(literals)
			if s < 256 {
				out = append(out, byte(s))
				continue
			}
			if s == 256 {
				break
			}
			if s -= 257; s >= len(d64LengthBase) {
				throw(d64Invalid)
			}
			length := d64LengthBase[s] + r.bits(d64LengthExtra[s])
			s = r.symbol(distances)
			back := d64DistBase[s]
			if s > 3 {
				back += r.bits(uint(s-2) >> 1)
			}
			if back > 65536 {
				throw(d64Invalid)
			}
			// The window starts out as zeros, and reaching into it is allowed.
			for ; back > len(out) && length > 0; length-- {
				out = append(out, 0)
			}
			if length > 0 {
				out = repeat(out, back, length)
			}
		}
	}
	return out, nil
}

func (r *d64Reader) trees() (literals, distances *d64Tree) {
	nl, nd, nc := r.bits(5)+257, r.bits(5)+1, r.bits(4)+4
	var codes [19]byte
	for _, i := range d64Order[:nc] {
		codes[i] = byte(r.bits(3))
	}
	tree := newD64Tree(codes[:])
	var lengths [288 + 32]byte
	for i := 0; i < nl+nd; {
		s := r.symbol(tree)
		if s <= 15 {
			lengths[i] = byte(s)
			i++
			continue
		}
		var value byte
		var n int
		switch s {
		case 16:
			if i == 0 {
				throw(d64Invalid)
			}
			value, n = lengths[i-1], r.bits(2)+3
		case 17:
			n = r.bits(3) + 3
		default:
			n = r.bits(7) + 11
		}
		if i+n > nl+nd {
			throw(d64Invalid)
		}
		for ; n > 0; n-- {
			lengths[i] = value
			i++
		}
	}
	if lengths[256] == 0 {
		throw(d64Invalid)
	}
	return newD64Tree(lengths[:nl]), newD64Tree(lengths[nl : nl+nd])
}

func d64Fixed() (literals, distances *d64Tree) {
	var l [288]byte
	for i := range l {
		switch {
		case i < 144 || i >= 280:
			l[i] = 8
		case i < 256:
			l[i] = 9
		default:
			l[i] = 7
		}
	}
	var d [32]byte
	for i := range d {
		d[i] = 5
	}
	return newD64Tree(l[:]), newD64Tree(d[:])
}
