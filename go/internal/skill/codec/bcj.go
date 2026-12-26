package codec

// decode undoes a filter of the xz format in place: Delta, or one of the branch
// converters that make jump targets of a processor relative again.
func (f xzFilter) decode(b []byte) {
	pc := f.property
	switch f.id {
	case 3:
		for i := int(f.property); i < len(b); i++ {
			b[i] += b[i-int(f.property)]
		}
	case 4:
		bcjX86(b, pc+5)
	case 5:
		for i := 0; i+4 <= len(b); i += 4 {
			if v := be.Uint32(b[i:]); v&0xfc000003 == 0x48000001 {
				be.PutUint32(b[i:], 0x48000001|(v-pc-uint32(i))&0x03fffffc)
			}
		}
	case 6:
		bcjIA64(b, pc)
	case 7:
		for i := 0; i+4 <= len(b); i += 4 {
			if v := le.Uint32(b[i:]); v>>24 == 0xeb {
				le.PutUint32(b[i:], 0xeb000000|(v<<2-pc-8-uint32(i))>>2&0xffffff)
			}
		}
	case 8:
		for i := 0; i+4 <= len(b); i += 2 {
			high, low := uint32(le.Uint16(b[i:])), uint32(le.Uint16(b[i+2:]))
			if high&0xf800 == 0xf000 && low&0xf800 == 0xf800 {
				v := ((high&0x7ff)<<11|low&0x7ff)<<1 - pc - 4 - uint32(i)
				le.PutUint16(b[i:], uint16(0xf000|v>>12&0x7ff))
				le.PutUint16(b[i+2:], uint16(0xf800|v>>1&0x7ff))
				i += 2
			}
		}
	case 9:
		for i := 0; i+4 <= len(b); i += 4 {
			v := be.Uint32(b[i:])
			if top := v >> 22; top == 0x100 || top == 0x1ff {
				v = (v<<2 - pc - uint32(i)) >> 2
				be.PutUint32(b[i:], -(v>>22&1)<<22&0x3fffffff|v&0x3fffff|0x40000000)
			}
		}
	case 10:
		for i := 0; i+4 <= len(b); i += 4 {
			v, at := le.Uint32(b[i:]), pc+uint32(i)
			if v>>26 == 0x25 {
				le.PutUint32(b[i:], 0x94000000|(v-at>>2)&0x03ffffff)
			} else if v>>24&0x9f == 0x90 {
				a := v>>29&3 | v>>3&0x1ffffc
				if (a+0x20000)&0x1c0000 == 0 {
					a -= at >> 12
					le.PutUint32(b[i:], 0x90000000|v&0x1f|a&3<<29|a&0x3fffc<<3|-(a&0x20000)&0xe00000)
				}
			}
		}
	case 11:
		bcjRISCV(b, pc)
	}
}

func bcjX86(b []byte, pc uint32) {
	edge := func(c byte) bool { return c == 0 || c == 0xff }
	number := [8]uint{0, 1, 2, 2, 3, 3, 3, 3}
	last, mask := -1, uint32(0)
	for i := 0; i+5 <= len(b); i++ {
		if b[i] != 0xe8 && b[i] != 0xe9 {
			continue
		}
		gap := i - last
		last = i
		if gap&^3 != 0 {
			mask = 0
		} else {
			mask = mask << (gap - 1) & 7
			if mask != 0 && (mask == 3 || mask > 4 || edge(b[i+4-int(number[mask])])) {
				mask = mask<<1 | 1
				continue
			}
		}
		if !edge(b[i+4]) {
			mask = mask<<1 | 1
			continue
		}
		src := le.Uint32(b[i+1:])
		var dest uint32
		for {
			dest = src - pc - uint32(i)
			if mask == 0 {
				break
			}
			shift := number[mask] * 8
			if !edge(byte(dest >> (24 - shift))) {
				break
			}
			src = dest ^ (1<<(32-shift) - 1)
		}
		le.PutUint32(b[i+1:], dest&0xffffff|-(dest>>24&1)<<24)
		i += 4
	}
}

func bcjIA64(b []byte, pc uint32) {
	branches := [32]byte{16: 4, 4, 6, 6, 0, 0, 7, 7, 4, 4, 0, 0, 4, 4}
	for i := 0; i+16 <= len(b); i += 16 {
		for slot := range 3 {
			if branches[b[i]&31]>>slot&1 == 0 {
				continue
			}
			bit := 5 + slot*41
			at, shift := i+bit>>3, bit&7
			var raw uint64
			for j := range 6 {
				raw |= uint64(b[at+j]) << (8 * j)
			}
			v := raw >> shift
			if v>>37&15 != 5 || v>>9&7 != 0 {
				continue
			}
			target := (uint32(v>>13&0xfffff)|uint32(v>>36&1)<<20)<<4 - pc - uint32(i)
			target >>= 4
			v = v&^(0x8fffff<<13) | uint64(target&0xfffff)<<13 | uint64(target&0x100000)<<16
			raw = raw&(1<<shift-1) | v<<shift
			for j := range 6 {
				b[at+j] = byte(raw >> (8 * j))
			}
		}
	}
}

func bcjRISCV(b []byte, pc uint32) {
	for i := 0; i+8 <= len(b); i += 2 {
		at := pc + uint32(i)
		switch v := le.Uint32(b[i:]); {
		case v&0xff == 0xef:
			if v&0x0d00 != 0 {
				continue
			}
			a := (v>>8&0xf0<<13 | v>>16&0xff<<9 | v>>24<<1) - at
			b[i+1] = byte(v>>8&15 | a>>8&0xf0)
			b[i+2] = byte(a>>16&15 | a>>7&16 | a<<4&0xe0)
			b[i+3] = byte(a>>4&0x7f | a>>13&0x80)
			i += 2
		case v&0x7f == 0x17:
			next := le.Uint32(b[i+4:])
			if v&0xe80 != 0 {
				if (v<<8^next)&0xf8003 != 3 {
					i += 4
					continue
				}
				le.PutUint32(b[i:], 0x117|next<<12)
				le.PutUint32(b[i+4:], v&0xfffff000+next>>20)
			} else {
				reg := v >> 27
				if (v-0x3100)&0x3f80 >= reg&0x1d {
					i += 2
					continue
				}
				a := be.Uint32(b[i+4:]) - at
				le.PutUint32(b[i:], 0x17|reg<<7|(a+0x800)&0xfffff000)
				le.PutUint32(b[i+4:], v>>12|a<<20)
			}
			i += 6
		}
	}
}
