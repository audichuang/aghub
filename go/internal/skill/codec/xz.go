package codec

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"hash/crc32"
	"hash/crc64"
	"math"
)

const xzMagic = "\xfd7zXZ\x00"

// XZ decodes a single xz stream, zip method 95; what follows it is ignored.
func XZ(data []byte, max int) (out []byte, err error) {
	defer catch(&err, lzmaDistance)
	in := &input{data: data}
	if string(in.take(6)) != xzMagic {
		throw("invalid XZ magic bytes")
	}
	flags := in.take(2)
	if le.Uint32(in.take(4)) != crc32.ChecksumIEEE(flags) {
		throw("XZ stream header CRC32 mismatch")
	}
	if flags[0] != 0 || flags[1]&0xf0 != 0 {
		throw("invalid XZ stream flags")
	}
	switch flags[1] {
	case 0, 1, 4, 10:
	default:
		throw("unsupported XZ check type")
	}

	blocks := uint64(0)
	for {
		filters := xzBlockHeader(in)
		if filters == nil {
			break
		}
		start := in.pos
		limit := max - len(out)
		if id := filters[0].id; id >= 4 && id <= 11 {
			// The Rust converters read ahead, and meet the damage there, by 4 KiB.
			limit |= 4095
		}
		block := lzma2(in, filters[len(filters)-1].property, limit)
		for i := len(filters) - 2; i >= 0; i-- {
			filters[i].decode(block)
		}
		if out = append(out, block...); len(out) > max {
			return out, nil
		}
		for range -(in.pos - start) & 3 {
			if in.byte() != 0 {
				throw("invalid XZ block padding")
			}
		}
		var sum []byte
		switch flags[1] {
		case 1:
			sum = le.AppendUint32(nil, crc32.ChecksumIEEE(block))
		case 4:
			sum = le.AppendUint64(nil, crc64.Checksum(block, crc64.MakeTable(crc64.ECMA)))
		case 10:
			full := sha256.Sum256(block)
			sum = full[:]
		}
		if !bytes.Equal(in.take(len(sum)), sum) {
			throw("invalid block checksum")
		}
		blocks++
	}
	xzIndex(in, blocks)

	sum := le.Uint32(in.take(4))
	footer := in.take(6)
	if sum != crc32.ChecksumIEEE(footer) {
		throw("stream footer CRC32 mismatch")
	}
	if string(in.take(2)) != "YZ" {
		throw("invalid XZ footer magic bytes")
	}
	if !bytes.Equal(footer[4:], flags) {
		throw("stream header and footer flags mismatch")
	}
	return out, nil
}

// xzIndex checks the index, whose leading zero byte has been read.
func xzIndex(in *input, blocks uint64) {
	start := in.pos - 1
	number := func() uint64 {
		from := in.pos
		for range 9 {
			if in.byte()&0x80 == 0 {
				return xzNumber(in.data[from:in.pos])
			}
		}
		throw("XZ multibyte integer too long")
		return 0
	}
	records := number()
	for range records {
		size := number()
		number()
		if size == 0 {
			throw("invalid index record unpadded size")
		}
	}
	for range -(in.pos - start) & 3 {
		if in.byte() != 0 {
			throw("invalid index padding")
		}
	}
	sum := crc32.ChecksumIEEE(in.data[start:in.pos])
	if le.Uint32(in.take(4)) != sum {
		throw("index CRC32 mismatch")
	}
	if records != blocks {
		throw("number of blocks processed doesn't match index records")
	}
}

func xzNumber(b []byte) (v uint64) {
	for i, c := range b {
		if i == 9 {
			throw("XZ multibyte integer too large")
		}
		v |= uint64(c&0x7f) << (7 * i)
		if c&0x80 == 0 {
			return v
		}
	}
	throw("incomplete XZ multibyte integer")
	return 0
}

type xzFilter struct {
	id       uint64
	property uint32
}

const xzLZMA2 = 0x21

// xzBlockHeader returns the filters of the next block, nil at the index.
func xzBlockHeader(in *input) (filters []xzFilter) {
	size := int(in.byte())
	if size == 0 {
		return nil
	}
	start := in.pos - 1
	h := in.take(size*4 + 3)
	end := len(h) - 4
	if le.Uint32(h[end:]) != crc32.ChecksumIEEE(in.data[start:start+1+end]) {
		throw("XZ block header CRC32 mismatch")
	}
	flags, at := h[0], 1
	if flags&0x3c != 0 {
		throw("reserved block flag bits are set")
	}
	number := func(missing string) uint64 {
		if at >= len(h) {
			throw(missing)
		}
		v := xzNumber(h[at:])
		for h[at]&0x80 != 0 {
			at++
		}
		at++
		return v
	}
	// The declared sizes are read, never checked, as in the Rust reader.
	if flags&0x40 != 0 {
		if at+8 > len(h) {
			throw("XZ block header too short for compressed size")
		}
		number("")
	}
	if flags&0x80 != 0 {
		number("XZ block header too short for uncompressed size")
	}

	for range flags&3 + 1 {
		f := xzFilter{id: number("XZ block header too short for filters")}
		switch {
		case f.id == 3 || f.id == xzLZMA2:
			name := "Delta"
			if f.id == xzLZMA2 {
				name = "LZMA2"
			}
			short := "XZ block header too short for " + name + " properties"
			if number(short) != 1 {
				throw("invalid " + name + " properties size")
			}
			if at >= len(h) {
				throw(short)
			}
			f.property = uint32(h[at]) + 1
			at++
			if f.id == xzLZMA2 {
				switch p := f.property - 1; {
				case p > 40:
					throw("invalid LZMA2 dictionary size")
				case p == 40:
					f.property = math.MaxUint32
				default:
					f.property = (2 | p&1) << (p/2 + 11)
				}
			}
		case f.id >= 4 && f.id <= 11:
			switch number("XZ block header too short for BCJ properties") {
			case 0:
			case 4:
				if at+4 > len(h) {
					throw("XZ block header too short for BCJ start offset")
				}
				f.property = le.Uint32(h[at:])
				at += 4
				if f.property%[]uint32{1, 4, 16, 4, 2, 4, 4, 2}[f.id-4] != 0 {
					throw("BCJ start offset not aligned to filter requirements")
				}
			default:
				throw("invalid BCJ properties size")
			}
		default:
			throw("unsupported filter type found")
		}
		filters = append(filters, f)
	}
	if filters[len(filters)-1].id != xzLZMA2 {
		throw("XZ block's last filter must be a LZMA2 filter")
	}
	for _, f := range filters[:len(filters)-1] {
		if f.id == xzLZMA2 {
			throw("LZMA2 must be the last XZ block filter")
		}
	}
	for ; at < end; at++ {
		if h[at] != 0 {
			throw("invalid XZ block header padding")
		}
	}
	if at != end {
		throw("invalid XZ block header CRC32 position")
	}
	return filters
}

// lzma2 decodes chunks up to the end marker or until there are over max bytes.
func lzma2(in *input, dictionary uint32, max int) []byte {
	window := math.MaxUint32
	if dictionary < math.MaxUint32-15 {
		window = (int(dictionary) + 15) &^ 15
	}
	d := &lzmaDecoder{}
	base := 0
	needDictionary, needProps := true, true
	for len(d.out) <= max {
		control := in.byte()
		if control == 0 {
			break
		}
		if control >= 0xe0 || control == 1 {
			needProps, needDictionary = true, false
			base = len(d.out)
		} else if needDictionary {
			throw("corrupted input data (LZMA2:0)")
		}
		if control < 0x80 {
			if control > 2 {
				throw("corrupted input data (LZMA2:2)")
			}
			size := int(binary.BigEndian.Uint16(in.take(2))) + 1
			d.out = append(d.out, in.take(min(size, max+1-len(d.out)))...)
			continue
		}
		size := int(control&0x1f)<<16 + int(binary.BigEndian.Uint16(in.take(2))) + 1
		packed := int(binary.BigEndian.Uint16(in.take(2))) + 1
		switch {
		case control >= 0xc0:
			needProps = false
			props := in.byte()
			if props > 224 {
				throw("corrupted input data (LZMA2:3)")
			}
			if props%9+props/9%5 > 4 {
				throw("corrupted input data (LZMA2:4)")
			}
			out := d.out
			d = newLZMA(props)
			d.out = out
		case needProps:
			throw("corrupted input data (LZMA2:1)")
		case control >= 0xa0:
			d.reset()
		}
		d.window, d.base = window, base
		if packed < 5 {
			throw("buffer len must >= 5")
		}
		if in.byte() != 0 {
			throw("first byte is 0")
		}
		in.take(packed - 1)
		d.start(in.data[in.pos-packed : in.pos])
		end := len(d.out) + size
		d.decode(min(end, max+1))
		if end > max+1 {
			break
		}
		if d.pos != packed || d.code != 0 || d.pending > 0 {
			throw("rc not finished or lz has pending")
		}
	}
	return d.out
}
