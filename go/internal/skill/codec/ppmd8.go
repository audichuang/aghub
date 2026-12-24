package codec

import "errors"

// PPMd variant I with its carryless range coder, after ppmd-rust. All model
// references are byte offsets into mem, 0 being none. A context is a unit of 12
// bytes: symbol count - 1, flags, frequency sum (2), first state (4), suffix (4).
// With a single symbol, that state sits at offset 2 instead. A state has 6 bytes:
// symbol, frequency, successor (4). A free unit holds a stamp, the next free one
// and its size in units.

const (
	ppmdDamaged = "Error during PPMd decoding"

	ppmdUnit     = 12
	ppmdState    = 6
	ppmdMaxFreq  = 124
	ppmdIndexes  = 38
	ppmdFree     = 0xffffffff
	ppmdRescaled = 1 << 2
	ppmdPrevHigh = 1 << 4
)

// errPPMdEnd is the range coder running dry, which ends the text without an error.
var errPPMdEnd = errors.New("end of PPMd input")

var (
	ppmdExpEscape  = [16]byte{25, 14, 9, 7, 5, 5, 4, 4, 4, 3, 3, 3, 2, 2, 2, 2}
	ppmdInitBinEsc = [8]uint32{0x3cdd, 0x1f3f, 0x59bf, 0x48f3, 0x64a1, 0x5abc, 0x6632, 0x6051}
)

type ppmdSee struct {
	sum          uint16
	shift, count byte
}

type ppmd struct {
	in             []byte
	low, code, rng uint32

	mem                         []byte
	minContext, maxContext      uint32
	found                       uint32
	orderFall, maxOrder         uint32
	initEsc, prevSuccess        uint32
	runLength, initRL           int32
	cutsOff                     bool
	size, glueCount             uint32
	loUnit, hiUnit, text, units uint32
	index2units                 [ppmdIndexes]uint32
	units2index                 [128]uint32
	free                        [ppmdIndexes]uint32
	stamps                      [ppmdIndexes]uint32
	ns2bs                       [256]uint32
	ns2index                    [260]uint32
	dummy                       ppmdSee
	see                         [24][32]ppmdSee
	binSum                      [25][64]uint16
}

// PPMd8 decodes zip method 98.
func PPMd8(data []byte, max int) (out []byte, err error) {
	p, err := newPPMd(data)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err == errPPMdEnd {
			err = nil
		}
	}()
	defer catch(&err, ppmdDamaged)
	for len(out) <= max {
		c := p.symbol()
		if c < 0 {
			if c != ppmdEnd || p.code != 0 {
				throw(ppmdDamaged)
			}
			break
		}
		out = append(out, byte(c))
	}
	return out, nil
}

func newPPMd(data []byte) (p *ppmd, err error) {
	defer ioError(&err)
	defer catch(&err, ppmdDamaged)
	in := &input{data: data}
	parameters := uint32(le.Uint16(in.take(2)))
	p = &ppmd{
		maxOrder: parameters&15 + 1,
		size:     (parameters>>4&0xff + 1) << 20,
		cutsOff:  parameters>>12 != 0,
		rng:      ppmdFree,
	}
	if p.maxOrder < 2 {
		throw(invalidZip + "Invalid PPMd parameter")
	}
	for range 4 {
		p.code = p.code<<8 | uint32(in.byte())
	}
	if p.code == ppmdFree {
		throw(invalidZip + "PPMd range coder initialization failed")
	}
	p.in = data[in.pos:]
	p.mem = make([]byte, p.size)

	k := uint32(0)
	for i := range uint32(ppmdIndexes) {
		step := i>>2 + 1
		if i >= 12 {
			step = 4
		}
		for range step {
			p.units2index[k] = i
			k++
		}
		p.index2units[i] = k
	}
	for i := range p.ns2bs {
		p.ns2bs[i] = 6
		if i < 11 {
			p.ns2bs[i] = uint32(min(i, 2)) * 2
		}
	}
	m, left := uint32(5), uint32(1)
	for i := range p.ns2index {
		if i < 5 {
			p.ns2index[i] = uint32(i)
			continue
		}
		p.ns2index[i] = m
		if left--; left == 0 {
			m++
			left = m - 4
		}
	}
	p.restart()
	return p, nil
}

func (p *ppmd) u32(at uint32) uint32       { return le.Uint32(p.mem[at:]) }
func (p *ppmd) setU32(at, v uint32)        { le.PutUint32(p.mem[at:], v) }
func (p *ppmd) count(c uint32) uint32      { return uint32(p.mem[c]) }
func (p *ppmd) setCount(c, v uint32)       { p.mem[c] = byte(v) }
func (p *ppmd) flags(c uint32) uint32      { return uint32(p.mem[c+1]) }
func (p *ppmd) setFlags(c, v uint32)       { p.mem[c+1] = byte(v) }
func (p *ppmd) sum(c uint32) uint32        { return uint32(le.Uint16(p.mem[c+2:])) }
func (p *ppmd) setSum(c, v uint32)         { le.PutUint16(p.mem[c+2:], uint16(v)) }
func (p *ppmd) stats(c uint32) uint32      { return p.u32(c + 4) }
func (p *ppmd) setStats(c, s uint32)       { p.setU32(c+4, s) }
func (p *ppmd) suffix(c uint32) uint32     { return p.u32(c + 8) }
func (p *ppmd) sym(s uint32) byte          { return p.mem[s] }
func (p *ppmd) freq(s uint32) uint32       { return uint32(p.mem[s+1]) }
func (p *ppmd) setFreq(s, v uint32)        { p.mem[s+1] = byte(v) }
func (p *ppmd) successor(s uint32) uint32  { return p.u32(s + 2) }
func (p *ppmd) setSuccessor(s, v uint32)   { p.setU32(s+2, v) }
func (p *ppmd) real(successor uint32) bool { return successor >= p.units }
func (p *ppmd) copyState(from, to uint32)  { copy(p.mem[to:to+ppmdState], p.mem[from:]) }
func (p *ppmd) copyUnits(from, to, n uint32) {
	copy(p.mem[to:to+n*ppmdUnit], p.mem[from:])
}

func (p *ppmd) state(s uint32) (v [ppmdState]byte) {
	copy(v[:], p.mem[s:])
	return v
}

func (p *ppmd) setState(s uint32, v [ppmdState]byte) { copy(p.mem[s:], v[:]) }

func (p *ppmd) swapStates(a, b uint32) {
	v := p.state(a)
	p.copyState(b, a)
	p.setState(b, v)
}

func (p *ppmd) insertNode(node, i uint32) {
	p.setU32(node, ppmdFree)
	p.setU32(node+4, p.free[i])
	p.setU32(node+8, p.index2units[i])
	p.free[i] = node
	p.stamps[i]++
}

func (p *ppmd) removeNode(i uint32) uint32 {
	node := p.free[i]
	p.free[i] = p.u32(node + 4)
	p.stamps[i]--
	return node
}

// insertUnits puts n units (up to 128) on the free lists, in two parts if need be.
func (p *ppmd) insertUnits(node, n uint32) {
	i := p.units2index[n-1]
	if p.index2units[i] != n {
		i--
		k := p.index2units[i]
		p.insertNode(node+k*ppmdUnit, n-k-1)
	}
	p.insertNode(node, i)
}

func (p *ppmd) splitBlock(node, old, new uint32) {
	p.insertUnits(node+p.index2units[new]*ppmdUnit, p.index2units[old]-p.index2units[new])
}

func (p *ppmd) glueFreeBlocks() {
	p.glueCount = 1 << 13
	p.stamps = [ppmdIndexes]uint32{}
	if p.loUnit != p.hiUnit {
		p.setU32(p.loUnit, 0)
	}

	var head, prev uint32
	for i := range p.free {
		next := p.free[i]
		p.free[i] = 0
		for next != 0 {
			node := next
			n := p.u32(node + 8)
			if prev == 0 {
				head = next
			} else {
				p.setU32(prev+4, next)
			}
			next = p.u32(node + 4)
			if n == 0 {
				continue
			}
			prev = node
			for {
				after := node + n*ppmdUnit
				if p.u32(after) != ppmdFree {
					break
				}
				n += p.u32(after + 8)
				p.setU32(node+8, n)
				p.setU32(after+8, 0)
			}
		}
	}
	if prev == 0 {
		head = 0
	} else {
		p.setU32(prev+4, 0)
	}

	for head != 0 {
		node := head
		n := p.u32(node + 8)
		head = p.u32(node + 4)
		if n == 0 {
			continue
		}
		for ; n > 128; n -= 128 {
			p.insertNode(node, ppmdIndexes-1)
			node += 128 * ppmdUnit
		}
		p.insertUnits(node, n)
	}
}

func (p *ppmd) allocRare(i uint32) uint32 {
	if p.glueCount == 0 {
		p.glueFreeBlocks()
		if p.free[i] != 0 {
			return p.removeNode(i)
		}
	}
	for j := i + 1; j < ppmdIndexes; j++ {
		if p.free[j] != 0 {
			block := p.removeNode(j)
			p.splitBlock(block, j, i)
			return block
		}
	}
	size := p.index2units[i] * ppmdUnit
	p.glueCount--
	if p.units-p.text > size {
		p.units -= size
		return p.units
	}
	return 0
}

func (p *ppmd) alloc(i uint32) uint32 {
	if p.free[i] != 0 {
		return p.removeNode(i)
	}
	size := p.index2units[i] * ppmdUnit
	if p.hiUnit-p.loUnit >= size {
		p.loUnit += size
		return p.loUnit - size
	}
	return p.allocRare(i)
}

func (p *ppmd) shrink(old, oldUnits, newUnits uint32) uint32 {
	i, j := p.units2index[oldUnits-1], p.units2index[newUnits-1]
	if i == j {
		return old
	}
	if p.free[j] != 0 {
		node := p.removeNode(j)
		p.copyUnits(old, node, newUnits)
		p.insertNode(old, i)
		return node
	}
	p.splitBlock(old, i, j)
	return old
}

func (p *ppmd) freeUnits(node, n uint32) { p.insertNode(node, p.units2index[n-1]) }

func (p *ppmd) freeUnit(node uint32) {
	if node != p.units {
		p.insertNode(node, 0)
	} else {
		p.units += ppmdUnit
	}
}

func (p *ppmd) expandText() {
	var count [ppmdIndexes]uint32
	if p.loUnit != p.hiUnit {
		p.setU32(p.loUnit, 0)
	}
	node := p.units
	for p.u32(node) == ppmdFree {
		n := p.u32(node + 8)
		p.setU32(node, 0)
		count[p.units2index[n-1]]++
		node += n * ppmdUnit
	}
	p.units = node

	for i, left := range count {
		p.stamps[i] -= left
		prev, next := uint32(0), p.free[i]
		for left > 0 {
			node := next
			next = p.u32(node + 4)
			if p.u32(node) != 0 {
				prev = node
				continue
			}
			if prev == 0 {
				p.free[i] = next
			} else {
				p.setU32(prev+4, next)
			}
			left--
		}
	}
}

func (p *ppmd) restart() {
	p.free = [ppmdIndexes]uint32{}
	p.stamps = [ppmdIndexes]uint32{}
	p.text = 0
	p.hiUnit = p.size
	p.units = p.hiUnit - p.size/8/ppmdUnit*7*ppmdUnit
	p.loUnit = p.units
	p.glueCount = 0
	p.orderFall = p.maxOrder
	p.initRL = -int32(min(p.maxOrder, 12)) - 1
	p.runLength = p.initRL
	p.prevSuccess = 0

	p.hiUnit -= ppmdUnit
	c, s := p.hiUnit, p.loUnit
	p.loUnit += 128 * ppmdUnit
	p.minContext, p.maxContext, p.found = c, c, s
	p.setFlags(c, 0)
	p.setCount(c, 255)
	p.setSum(c, 257)
	p.setStats(c, s)
	p.setU32(c+8, 0)
	for i := range uint32(256) {
		p.setState(s+i*ppmdState, [ppmdState]byte{byte(i), 1})
	}

	i := uint32(0)
	for m := range p.binSum {
		for p.ns2index[i] == uint32(m) {
			i++
		}
		for k := range p.binSum[m] {
			p.binSum[m][k] = uint16(1<<14 - ppmdInitBinEsc[k&7]/(i+1))
		}
	}
	i = 0
	for m := range p.see {
		for p.ns2index[i+3] == uint32(m)+3 {
			i++
		}
		for k := range p.see[m] {
			p.see[m][k] = ppmdSee{sum: uint16((2*i + 5) << 3), shift: 3, count: 7}
		}
	}
	p.dummy = ppmdSee{shift: 7, count: 64}
}

func (p *ppmd) findState(c uint32, symbol byte) uint32 {
	s := p.stats(c)
	for p.sym(s) != symbol {
		s += ppmdState
	}
	return s
}

// high3 and high4 flag symbols from 0x40 on.
func high3(symbol byte) uint32 { return (uint32(symbol) + 0xc0) >> 5 & 8 }
func high4(symbol byte) uint32 { return (uint32(symbol) + 0xc0) >> 4 & 16 }

func (p *ppmd) setOneState(c, s uint32) {
	symbol, freq, successor := p.sym(s), p.freq(s), p.successor(s)
	p.setFlags(c, p.flags(c)&ppmdPrevHigh+high3(symbol))
	p.mem[c+2] = symbol
	p.setFreq(c+2, (freq+11)>>3)
	p.setSuccessor(c+2, successor)
}

func (p *ppmd) refresh(c, oldUnits, scale uint32) {
	count := p.count(c)
	s := p.shrink(p.stats(c), oldUnits, (count+2)>>1)
	p.setStats(c, s)
	if p.sum(c) >= 1<<15 {
		scale |= 1
	}
	escape, sum := p.sum(c), uint32(0)
	high := uint32(0)
	for i := uint32(0); i <= count; i++ {
		freq := p.freq(s)
		escape -= freq
		freq = (freq + scale) >> scale
		sum += freq
		p.setFreq(s, freq)
		high |= uint32(p.sym(s)) + 0xc0
		s += ppmdState
	}
	p.setSum(c, sum+(escape+scale)>>scale)
	p.setFlags(c, p.flags(c)&(ppmdPrevHigh+ppmdRescaled*scale)+high>>5&8)
}

func (p *ppmd) cutOff(c, order uint32) uint32 {
	count := int32(p.count(c))
	if count == 0 {
		s := c + 2
		if next := p.successor(s); p.real(next) {
			if order < p.maxOrder {
				next = p.cutOff(next, order+1)
			} else {
				next = 0
			}
			p.setSuccessor(s, next)
			if next != 0 || order <= 9 {
				return c
			}
		}
		p.freeUnit(c)
		return 0
	}

	units := uint32(count+2) >> 1
	i := p.units2index[units-1]
	stats := p.stats(c)
	if stats-p.units <= 1<<14 && stats <= p.free[i] {
		node := p.removeNode(i)
		p.setStats(c, node)
		p.copyUnits(stats, node, units)
		if stats != p.units {
			p.insertNode(stats, i)
		} else {
			p.units += p.index2units[i] * ppmdUnit
		}
		stats = node
	}

	for s := stats + uint32(count)*ppmdState; ; s -= ppmdState {
		next := p.successor(s)
		switch {
		case !p.real(next):
			last := stats + uint32(count)*ppmdState
			count--
			if order == 0 {
				p.swapStates(s, last)
				p.setSuccessor(last, 0)
			} else if s != last {
				p.copyState(last, s)
			}
		case order < p.maxOrder:
			p.setSuccessor(s, p.cutOff(next, order+1))
		default:
			p.setSuccessor(s, 0)
		}
		if s == stats {
			break
		}
	}

	if count != int32(p.count(c)) && order != 0 {
		if count < 0 {
			p.freeUnits(stats, units)
			p.freeUnit(c)
			return 0
		}
		p.setCount(c, uint32(count))
		if count == 0 {
			p.setOneState(c, stats)
			p.freeUnits(stats, units)
		} else {
			scale := uint32(0)
			if p.sum(c) > 16*uint32(count) {
				scale = 1
			}
			p.refresh(c, units, scale)
		}
	}
	return c
}

func (p *ppmd) usedMemory() uint32 {
	n := uint32(0)
	for i, stamp := range p.stamps {
		n += stamp * p.index2units[i]
	}
	return p.size - (p.hiUnit - p.loUnit) - (p.units - p.text) - n*ppmdUnit
}

// restoreModel makes room after an allocation for the context broken failed.
func (p *ppmd) restoreModel(broken uint32) {
	p.text = 0
	c := p.maxContext
	for ; c != broken; c = p.suffix(c) {
		n := p.count(c) - 1
		p.setCount(c, n)
		if n == 0 {
			s := p.stats(c)
			p.setOneState(c, s)
			p.freeUnit(s)
		} else {
			p.refresh(c, (n+3)>>1, 0)
		}
	}
	for ; c != p.minContext; c = p.suffix(c) {
		n := p.count(c)
		if n == 0 {
			p.setFreq(c+2, (p.freq(c+2)+1)>>1)
			continue
		}
		p.setSum(c, p.sum(c)+4)
		if p.sum(c) > 128+4*n {
			p.refresh(c, (n+2)>>1, 1)
		}
	}

	if !p.cutsOff || p.usedMemory() < p.size>>1 {
		p.restart()
	} else {
		for p.suffix(p.maxContext) != 0 {
			p.maxContext = p.suffix(p.maxContext)
		}
		for {
			p.cutOff(p.maxContext, 0)
			p.expandText()
			if p.usedMemory() <= 3*(p.size>>2) {
				break
			}
		}
		p.glueCount = 0
		p.orderFall = p.maxOrder
	}
	p.minContext = p.maxContext
}

// createSuccessors returns 0 when memory runs out. first, unless 0, is the state
// of the found symbol in the suffix of c.
func (p *ppmd) createSuccessors(skip bool, first, c uint32) uint32 {
	up := p.successor(p.found)
	var path []uint32
	if !skip {
		path = append(path, p.found)
	}
	for p.suffix(c) != 0 {
		c = p.suffix(c)
		s := first
		first = 0
		switch {
		case s != 0:
		case p.count(c) != 0:
			s = p.findState(c, p.sym(p.found))
			if freq := p.freq(s); freq < ppmdMaxFreq-9 {
				p.setFreq(s, freq+1)
				p.setSum(c, p.sum(c)+1)
			}
		default:
			s = c + 2
			if freq := p.freq(s); p.count(p.suffix(c)) == 0 && freq < 24 {
				p.setFreq(s, freq+1)
			}
		}
		if next := p.successor(s); next != up {
			c = next
			if len(path) == 0 {
				return c
			}
			break
		}
		path = append(path, s)
	}

	symbol := p.mem[up]
	up++
	flags := high4(p.sym(p.found)) + high3(symbol)
	freq := p.freq(c + 2)
	if p.count(c) != 0 {
		cf := p.freq(p.findState(c, symbol)) - 1
		s0 := p.sum(c) - p.count(c) - cf
		if 2*cf <= s0 {
			freq = 1
			if 5*cf > s0 {
				freq = 2
			}
		} else {
			freq = 1 + (cf+2*s0-3)/s0
		}
	}
	for i := len(path) - 1; i >= 0; i-- {
		var made uint32
		switch {
		case p.hiUnit != p.loUnit:
			p.hiUnit -= ppmdUnit
			made = p.hiUnit
		case p.free[0] != 0:
			made = p.removeNode(0)
		default:
			if made = p.allocRare(0); made == 0 {
				return 0
			}
		}
		p.setFlags(made, flags)
		p.setCount(made, 0)
		p.mem[made+2] = symbol
		p.setFreq(made+2, freq)
		p.setSuccessor(made+2, up)
		p.setU32(made+8, c)
		p.setSuccessor(path[i], made)
		c = made
	}
	return c
}

// reduceOrder returns 0 when memory runs out.
func (p *ppmd) reduceOrder(first, c uint32) uint32 {
	start := c
	up := p.text
	p.setSuccessor(p.found, up)
	p.orderFall++
	var s uint32
	for {
		switch {
		case first != 0:
			c = p.suffix(c)
			s, first = first, 0
		case p.suffix(c) == 0:
			return c
		default:
			c = p.suffix(c)
			if p.count(c) != 0 {
				s = p.findState(c, p.sym(p.found))
				if freq := p.freq(s); freq < ppmdMaxFreq-9 {
					p.setFreq(s, freq+2)
					p.setSum(c, p.sum(c)+2)
				}
			} else {
				s = c + 2
				if freq := p.freq(s); freq < 32 {
					p.setFreq(s, freq+1)
				}
			}
		}
		if p.successor(s) != 0 {
			break
		}
		p.setSuccessor(s, up)
		p.orderFall++
	}
	if p.successor(s) <= up {
		found := p.found
		p.found = s
		p.setSuccessor(s, p.createSuccessors(false, 0, c))
		p.found = found
	}
	next := p.successor(s)
	if p.orderFall == 1 && start == p.maxContext {
		p.setSuccessor(p.found, next)
		p.text--
	}
	return next
}

func (p *ppmd) updateModel() {
	next, freq, symbol := p.successor(p.found), p.freq(p.found), p.sym(p.found)
	s := uint32(0)
	if c := p.suffix(p.minContext); freq < ppmdMaxFreq/4 && c != 0 {
		if p.count(c) == 0 {
			s = c + 2
			if f := p.freq(s); f < 32 {
				p.setFreq(s, f+1)
			}
		} else {
			s = p.stats(c)
			if p.sym(s) != symbol {
				s = p.findState(c, symbol)
				if p.freq(s) >= p.freq(s-ppmdState) {
					p.swapStates(s, s-ppmdState)
					s -= ppmdState
				}
			}
			if f := p.freq(s); f < ppmdMaxFreq-9 {
				p.setFreq(s, f+2)
				p.setSum(c, p.sum(c)+2)
			}
		}
	}

	c := p.maxContext
	if p.orderFall == 0 && next != 0 {
		made := p.createSuccessors(true, s, p.minContext)
		p.setSuccessor(p.found, made)
		if made == 0 {
			p.restoreModel(c)
			return
		}
		p.minContext, p.maxContext = made, made
		return
	}

	p.mem[p.text] = symbol
	p.text++
	if p.text >= p.units {
		p.restoreModel(c)
		return
	}
	last := p.text
	switch {
	case next == 0:
		next = p.reduceOrder(s, p.minContext)
	case !p.real(next):
		next = p.createSuccessors(false, s, p.minContext)
	}
	if next == 0 {
		p.restoreModel(c)
		return
	}
	if p.orderFall--; p.orderFall == 0 {
		last = next
		if p.maxContext != p.minContext {
			p.text--
		}
	}

	flag := high3(symbol)
	count := p.count(p.minContext)
	s0 := p.sum(p.minContext) - count - freq
	for ; c != p.minContext; c = p.suffix(c) {
		var sum uint32
		n := p.count(c)
		if n != 0 {
			if n&1 != 0 {
				units := (n + 1) >> 1
				if i := p.units2index[units-1]; i != p.units2index[units] {
					node := p.alloc(i + 1)
					if node == 0 {
						p.restoreModel(c)
						return
					}
					old := p.stats(c)
					p.copyUnits(old, node, units)
					p.insertNode(old, i)
					p.setStats(c, node)
				}
			}
			sum = p.sum(c)
			if 3*n+1 < count {
				sum++
			}
		} else {
			s := p.alloc(0)
			if s == 0 {
				p.restoreModel(c)
				return
			}
			p.copyState(c+2, s)
			p.setStats(c, s)
			f := p.freq(s)
			if f < ppmdMaxFreq/4-1 {
				f <<= 1
			} else {
				f = ppmdMaxFreq - 4
			}
			p.setFreq(s, f)
			sum = f + p.initEsc
			if count > 2 {
				sum++
			}
		}

		cf, sf := 2*(sum+6)*freq, s0+sum
		if cf < 6*sf {
			f := uint32(1)
			if cf > sf {
				f++
			}
			if cf >= 4*sf {
				f++
			}
			cf = f
			sum += 4
		} else {
			f := uint32(4)
			for _, k := range [3]uint32{9, 12, 15} {
				if cf > k*sf {
					f++
				}
			}
			cf = f
			sum += cf
		}
		s := p.stats(c) + (n+1)*ppmdState
		p.mem[s] = symbol
		p.setFreq(s, cf)
		p.setSuccessor(s, last)
		p.setCount(c, n+1)
		p.setFlags(c, p.flags(c)|flag)
		p.setSum(c, sum)
	}
	p.minContext, p.maxContext = next, next
}

func (p *ppmd) rescale() {
	c := p.minContext
	stats := p.stats(c)
	s := p.found
	if s != stats {
		v := p.state(s)
		for ; s != stats; s -= ppmdState {
			p.copyState(s-ppmdState, s)
		}
		p.setState(s, v)
	}
	sum := p.freq(s)
	escape := p.sum(c) - sum
	adder := uint32(0)
	if p.orderFall != 0 {
		adder = 1
	}
	sum = (sum + 4 + adder) >> 1
	p.setFreq(s, sum)
	count := p.count(c)
	for range count {
		s += ppmdState
		freq := p.freq(s)
		escape -= freq
		freq = (freq + adder) >> 1
		sum += freq
		p.setFreq(s, freq)
		if freq > p.freq(s-ppmdState) {
			v := p.state(s)
			to := s
			for {
				p.copyState(to-ppmdState, to)
				to -= ppmdState
				if to == stats || freq <= p.freq(to-ppmdState) {
					break
				}
			}
			p.setState(to, v)
		}
	}

	if p.freq(s) == 0 {
		dropped := uint32(0)
		for p.freq(s) == 0 {
			dropped++
			s -= ppmdState
		}
		escape += dropped
		left := count - dropped
		p.setCount(c, left)
		units := (count + 2) >> 1
		if left == 0 {
			freq := min((2*p.freq(stats)+escape-1)/escape, ppmdMaxFreq/3)
			p.setFlags(c, p.flags(c)&ppmdPrevHigh+high3(p.sym(stats)))
			p.copyState(stats, c+2)
			p.setFreq(c+2, freq)
			p.found = c + 2
			p.insertNode(stats, p.units2index[units-1])
			return
		}
		if now := (left + 2) >> 1; now != units {
			p.setStats(c, p.shrink(stats, units, now))
		}
	}
	p.setSum(c, sum+escape-escape>>1)
	p.setFlags(c, p.flags(c)|ppmdRescaled)
	p.found = p.stats(c)
}

// escape estimates how likely the symbol is absent from the context.
func (p *ppmd) escape(masked uint32) (*ppmdSee, uint32) {
	c := p.minContext
	count := p.count(c)
	if count == 0xff {
		return &p.dummy, 1
	}
	i := p.flags(c)
	if p.sum(c) > 11*(count+1) {
		i++
	}
	if 2*count < p.count(p.suffix(c))+masked {
		i += 2
	}
	see := &p.see[p.ns2index[count+2]-3][i]
	freq := see.sum >> see.shift
	see.sum -= freq
	return see, uint32(max(freq, 1))
}

func (p *ppmd) nextContext() {
	next := p.successor(p.found)
	if p.orderFall == 0 && p.real(next) {
		p.minContext, p.maxContext = next, next
	} else {
		p.updateModel()
	}
}

func (p *ppmd) divide(sum uint32) uint32 {
	p.rng /= sum
	return p.code / p.rng
}

func (p *ppmd) narrow(start, size uint32) {
	start *= p.rng
	p.low += start
	p.code -= start
	p.rng *= size
}

func (p *ppmd) normalize() {
	for {
		if p.low^(p.low+p.rng) >= 1<<24 {
			if p.rng >= 1<<15 {
				return
			}
			p.rng = -p.low & (1<<15 - 1)
		}
		if len(p.in) == 0 {
			panic(fail{errPPMdEnd})
		}
		p.code = p.code<<8 | uint32(p.in[0])
		p.in = p.in[1:]
		p.rng <<= 8
		p.low <<= 8
	}
}

const ppmdEnd, ppmdError = -1, -2

func (p *ppmd) symbol() int {
	var masked [256]bool
	c := p.minContext
	if count := p.count(c); count != 0 {
		stats := p.stats(c)
		sum := min(p.sum(c), p.rng)
		at := p.divide(sum)
		low := uint32(0)
		for i := uint32(0); i <= count; i++ {
			s := stats + i*ppmdState
			freq := p.freq(s)
			if at-low >= freq {
				low += freq
				continue
			}
			p.narrow(low, freq)
			p.normalize()
			p.found = s
			symbol := p.sym(s)
			p.prevSuccess = 0
			total := p.sum(c)
			p.setSum(c, total+4)
			p.setFreq(s, freq+4)
			if i == 0 {
				if 2*freq >= total {
					p.prevSuccess = 1
					p.runLength++
				}
				if freq+4 > ppmdMaxFreq {
					p.rescale()
				}
			} else if freq+4 > p.freq(s-ppmdState) {
				p.swapStates(s, s-ppmdState)
				p.found = s - ppmdState
				if freq+4 > ppmdMaxFreq {
					p.rescale()
				}
			}
			p.nextContext()
			return int(symbol)
		}
		p.prevSuccess = 0
		if at >= sum {
			return ppmdError
		}
		p.narrow(low, sum-low)
		p.mask(&masked, stats, count)
	} else {
		s := c + 2
		freq := p.freq(s)
		prob := &p.binSum[p.ns2index[freq-1]][p.prevSuccess+uint32(p.runLength)>>26&0x20+p.ns2bs[p.count(p.suffix(c))]+p.flags(c)]
		pr := uint32(*prob)
		size := p.rng >> 14 * pr
		pr -= (pr + 32) >> 7
		if p.code < size {
			*prob = uint16(pr + 128)
			p.rng = size
			p.normalize()
			symbol := p.sym(s)
			p.found = s
			p.prevSuccess = 1
			p.runLength++
			if freq < 196 {
				p.setFreq(s, freq+1)
			}
			p.nextContext()
			return int(symbol)
		}
		*prob = uint16(pr)
		p.initEsc = uint32(ppmdExpEscape[pr>>10])
		p.low += size
		p.code -= size
		p.rng = p.rng&^(1<<14-1) - size
		masked[p.sym(s)] = true
		p.prevSuccess = 0
	}

	for {
		p.normalize()
		c := p.minContext
		known := p.count(c)
		for {
			p.orderFall++
			if c = p.suffix(c); c == 0 {
				return ppmdEnd
			}
			if p.count(c) != known {
				break
			}
		}
		p.minContext = c
		stats, count := p.stats(c), p.count(c)
		high := uint32(0)
		for i := uint32(0); i <= count; i++ {
			if s := stats + i*ppmdState; !masked[p.sym(s)] {
				high += p.freq(s)
			}
		}
		see, sum := p.escape(known)
		sum += high
		limit := min(sum, p.rng)
		at := p.divide(limit)
		if at < high {
			s, low := stats, uint32(0)
			for ; ; s += ppmdState {
				if masked[p.sym(s)] {
					continue
				}
				if at-low < p.freq(s) {
					break
				}
				low += p.freq(s)
			}
			freq := p.freq(s)
			p.narrow(low, freq)
			p.normalize()
			if see.shift < 7 {
				if see.count--; see.count == 0 {
					see.sum <<= 1
					see.count = byte(3 << see.shift)
					see.shift++
				}
			}
			p.found = s
			symbol := p.sym(s)
			p.runLength = p.initRL
			p.setSum(c, p.sum(c)+4)
			p.setFreq(s, freq+4)
			if freq+4 > ppmdMaxFreq {
				p.rescale()
			}
			p.updateModel()
			return int(symbol)
		}
		if at >= limit {
			return ppmdError
		}
		p.narrow(high, limit-high)
		see.sum += uint16(sum)
		p.mask(&masked, stats, count)
	}
}

func (p *ppmd) mask(masked *[256]bool, stats, count uint32) {
	for i := uint32(0); i <= count; i++ {
		masked[p.sym(stats+i*ppmdState)] = true
	}
}
