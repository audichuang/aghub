package skill

// The read side of the zip crate the Rust version uses (9.6.0): which archives
// are accepted, which entry wins, and the message for each one that is not.
// archive/zip disagrees on all three, so it is used here only for writing.

import (
	"bytes"
	"compress/bzip2"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"math"
	"math/bits"
	"slices"
	"unicode/utf8"
)

const (
	sigLocal     = "PK\x03\x04"
	sigCentral   = "PK\x01\x02"
	sigEnd       = "PK\x05\x06"
	sigEnd64     = "PK\x06\x06"
	sigLocator64 = "PK\x06\x07"
)

var le = binary.LittleEndian

type zipFile struct {
	data                 []byte // the whole archive
	name                 string // raw bytes
	flags, method        uint16
	crc                  uint32
	csize, usize, header uint64
	aes                  bool
}

func badZip(msg string) *Error      { return failf(ErrZip, "invalid Zip archive: %s", msg) }
func unsupported(msg string) *Error { return failf(ErrZip, "unsupported Zip archive: %s", msg) }
func shortRead() *Error             { return failf(ErrZip, "i/o error: failed to fill whole buffer") }

// block returns the fixed-size record at off, checking its signature.
func block(data []byte, off uint64, size int, sig, kind, wrongSig string) ([]byte, *Error) {
	if off > uint64(len(data)) || uint64(len(data))-off < uint64(size) {
		return nil, badZip("Unexpected end of zip::format::blocks::" + kind)
	}
	b := data[off : off+uint64(size)]
	if string(b[:4]) != sig {
		return nil, badZip(wrongSig)
	}
	return b, nil
}

func addSat(a, b uint64) uint64 {
	if sum, carry := bits.Add64(a, b, 0); carry == 0 {
		return sum
	}
	return math.MaxUint64
}

// zipEnd is what an end-of-central-directory record says.
type zipEnd struct {
	offset, size, count uint64 // of the central directory, as recorded
	disk, diskCD        uint32
	shift               uint64 // bytes prepended to the archive
	at                  uint64 // position of the record
}

// readZip lists the entries. Entries with identical raw names collapse: the last
// one, at the first one's position.
func readZip(data []byte) ([]*zipFile, *Error) {
	low := max(0, len(data)-(32+4+1<<16))
	var dirErr, endErr *Error
	for end := len(data); ; {
		i := bytes.LastIndex(data[low:end], []byte(sigEnd))
		if i < 0 {
			break
		}
		end = low + i
		info, parsed, err := endRecord(data, uint64(end))
		if err != nil {
			// A record that does not even parse never replaces an earlier reason.
			if parsed || endErr == nil {
				endErr = err
			}
			continue
		}
		files, err := readDirectory(data, info)
		if err == nil {
			return files, nil
		}
		if info.offset+info.shift+info.size == info.at {
			return nil, err
		}
		dirErr, endErr = err, nil
	}
	switch {
	case dirErr != nil:
		return nil, dirErr
	case endErr != nil:
		return nil, endErr
	}
	return nil, badZip("Could not find EOCD")
}

// endRecord reads the record at pos; parsed reports that it was well formed.
func endRecord(data []byte, pos uint64) (info zipEnd, parsed bool, err *Error) {
	b, err := block(data, pos, 22, sigEnd, "Zip32CDEBlock", "Invalid Central Directory End header")
	if err != nil {
		return info, false, err
	}
	if uint64(le.Uint16(b[20:])) > uint64(len(data))-pos-22 {
		return info, false, badZip("EOCD comment exceeds file boundary")
	}
	disk, diskCD := le.Uint16(b[4:]), le.Uint16(b[6:])
	onDisk, total := le.Uint16(b[8:]), le.Uint16(b[10:])
	size, offset := le.Uint32(b[12:]), le.Uint32(b[16:])

	zip64 := total == math.MaxUint16 || size == math.MaxUint32 || offset == math.MaxUint32
	if zip64 && pos >= 20 && string(data[pos-20:pos-16]) == sigLocator64 {
		info, err = endRecord64(data, pos-20)
		return info, true, err
	}
	if disk != 0 || diskCD != 0 || onDisk != total {
		return info, true, badZip("Multi-disk ZIP files are not supported")
	}
	info = zipEnd{offset: uint64(offset), size: uint64(size), count: uint64(onDisk), at: pos}
	if total == 0 {
		if info.offset > pos {
			return info, true, badZip("Invalid CDFH offset in EOCD")
		}
		info.shift = pos - info.offset
		return info, true, nil
	}
	if info.offset >= pos {
		return info, true, badZip("Invalid CDFH offset in EOCD")
	}
	// The directory normally ends where this record starts; else take the first
	// header after the recorded offset.
	if start := pos - info.size; info.size <= pos && start >= info.offset && bytes.HasPrefix(data[start:], []byte(sigCentral)) {
		info.shift = start - info.offset
		return info, true, nil
	}
	i := bytes.Index(data[info.offset:pos], []byte(sigCentral))
	if i < 0 {
		return info, true, badZip("No CDFH found")
	}
	info.shift = uint64(i)
	return info, true, nil
}

func endRecord64(data []byte, locator uint64) (zipEnd, *Error) {
	diskCD := le.Uint32(data[locator+4:])
	recorded := le.Uint64(data[locator+8:])
	if recorded >= locator {
		return zipEnd{}, badZip("Invalid EOCD64 Locator CD offset")
	}
	if le.Uint32(data[locator+16:]) > 1 {
		return zipEnd{}, badZip("Multi-disk ZIP files are not supported")
	}

	// try returns nil, nil for a record whose file count cannot fit before it.
	try := func(at uint64) (*zipEnd, *Error) {
		b, err := block(data, at, 56, sigEnd64, "Zip64CDEBlock", "Invalid ZIP64 Central Directory End header")
		if err != nil {
			return nil, err
		}
		record, length := le.Uint64(b[4:]), locator-at
		switch {
		case record < 40:
			return nil, badZip("Low EOCD64 record size")
		case addSat(record, 12) > length:
			return nil, badZip("EOCD64 extends beyond EOCD64 locator")
		case le.Uint32(b[20:]) != diskCD:
			return nil, badZip("Invalid EOCD64: inconsistency with Locator data")
		case le.Uint32(b[16:]) != 0 || le.Uint64(b[24:]) != le.Uint64(b[32:]):
			return nil, badZip("Multi-disk ZIP files are not supported")
		case record+12 != length:
			return nil, badZip("Invalid EOCD64: inconsistent length")
		}
		info := &zipEnd{
			offset: le.Uint64(b[48:]), size: le.Uint64(b[40:]), count: le.Uint64(b[32:]),
			disk: le.Uint32(b[16:]), diskCD: le.Uint32(b[20:]),
			shift: at - recorded, at: at,
		}
		hi, need := bits.Mul64(info.count, 46)
		if hi != 0 {
			need = math.MaxUint64
		}
		if at < addSat(need, info.offset) {
			return nil, nil
		}
		return info, nil
	}

	var reason *Error
	// The recorded position first, then every later signature before the locator.
	at := recorded
	if at+4 <= locator && bytes.HasPrefix(data[at:], []byte(sigEnd64)) {
		info, err := try(at)
		if info != nil {
			return *info, nil
		}
		reason = err
	}
	for at = recorded; ; at++ {
		i := bytes.Index(data[at:locator], []byte(sigEnd64))
		if i < 0 {
			break
		}
		at += uint64(i)
		info, err := try(at)
		switch {
		case info != nil:
			return *info, nil
		case err != nil:
			reason = err
		case reason == nil:
			reason = badZip("Invalid EOCD64: inconsistent number of files")
		}
	}
	if reason == nil {
		reason = badZip("Could not find EOCD64")
	}
	return zipEnd{}, reason
}

func readDirectory(data []byte, info zipEnd) ([]*zipFile, *Error) {
	at, carry := bits.Add64(info.offset, info.shift, 0)
	if carry != 0 {
		return nil, badZip("Invalid central directory size or offset")
	}
	if info.disk != info.diskCD {
		return nil, unsupported("Support for multi-disk files is not implemented")
	}
	var files []*zipFile
	index := map[string]int{}
	for n := uint64(0); n < info.count; n++ {
		b, err := block(data, at, 46, sigCentral, "ZipCentralEntryBlock", "Invalid Central Directory header")
		if err != nil {
			return nil, err
		}
		rest := data[at+46:]
		var field [3][]byte // name, extra, comment
		for i, off := range []int{28, 30, 32} {
			length := int(le.Uint16(b[off:]))
			if length > len(rest) {
				return nil, badZip("Variable-length field extends beyond file boundary")
			}
			field[i], rest = rest[:length], rest[length:]
		}
		f := &zipFile{
			data: data, name: string(field[0]),
			flags: le.Uint16(b[8:]), method: le.Uint16(b[10:]), crc: le.Uint32(b[16:]),
			csize: uint64(le.Uint32(b[20:])), usize: uint64(le.Uint32(b[24:])), header: uint64(le.Uint32(b[42:])),
		}
		if err := f.extraFields(field[1]); err != nil {
			return nil, err
		}
		if _, carry := bits.Add64(f.header, at, 0); carry != 0 {
			return nil, badZip("Archive header is too large")
		}
		at = uint64(len(data) - len(rest))
		if i, ok := index[f.name]; ok {
			files[i] = f
			continue
		}
		index[f.name] = len(files)
		files = append(files, f)
	}
	for _, f := range files {
		if f.header, carry = bits.Add64(f.header, info.shift, 0); carry != 0 {
			return nil, badZip("Archive header is too large")
		}
	}
	return files, nil
}

// extraFields parses a central extra-data block, then applies the fields that
// change how the entry is read.
func (f *zipFile) extraFields(extra []byte) *Error {
	const sentinel = math.MaxUint32
	var sizes, offsets []func()
	var paths [][]byte // unicode path fields
	var aesMethods []uint16
	rest := extra
	// take consumes n bytes of the whole block, not only of the current field.
	take := func(n int) []byte {
		if n > len(rest) {
			rest = nil
			return nil
		}
		b := rest[:n]
		rest = rest[n:]
		return b
	}
	for len(rest) >= 2 {
		id := le.Uint16(take(2))
		known := false
		switch id {
		case 0x0001, 0x000a, 0x5455, 0x6375, 0x7075, 0x9901, 0xa11e, 0xd935:
			known = true
		}
		head := take(2)
		if head == nil {
			if known {
				return badZip(fmt.Sprintf("Extra field 0x%04X header truncated", id))
			}
			break
		}
		length := int(le.Uint16(head))
		switch id {
		case 0x0001:
			used := 0
			var values [3]*uint64
			for i, v := range []uint64{f.usize, f.csize, f.header} {
				if v != sentinel {
					continue
				}
				b := []byte(nil)
				if used+8 <= length {
					b = take(8)
				}
				if b == nil {
					return badZip("ZIP64 extra field truncated")
				}
				used += 8
				n := le.Uint64(b)
				values[i] = &n
			}
			take(min(length-used, len(rest)))
			usize, csize := f.usize, f.csize
			if values[0] != nil || values[1] != nil {
				if values[0] != nil {
					usize = *values[0]
				}
				if values[1] != nil {
					csize = *values[1]
				}
				sizes = append(sizes, func() { f.usize, f.csize = usize, csize })
			}
			if v := values[2]; v != nil {
				offsets = append(offsets, func() { f.header = *v })
			}
		case 0x5455:
			if length == 0 {
				return badZip("Extended timestamp field is empty")
			}
			if take(1) == nil {
				return shortRead()
			}
			left := length - 1
			if left >= 4 {
				if take(4) == nil {
					return shortRead()
				}
				left -= 4
			}
			if left > len(rest) {
				return badZip("unexpected EOF in central header of Extended Timestamp extra field")
			}
			take(left)
		case 0x6375, 0x7075:
			head := take(5)
			if head == nil {
				return shortRead()
			}
			if length < 5 {
				return badZip("Unicode extra field is too small")
			}
			content := take(length - 5)
			if content == nil {
				return shortRead()
			}
			if id == 0x7075 {
				paths = append(paths, append(head[1:5:5], content...))
			}
		case 0x9901:
			if length != 7 {
				return unsupported("AES extra data field has an unsupported length")
			}
			head := take(4)
			if head == nil {
				return shortRead()
			}
			mode := take(1)
			switch {
			case mode == nil:
				return badZip("AES extra field truncated")
			case le.Uint16(head[2:]) != 0x4541:
				return badZip("Invalid AES vendor")
			case le.Uint16(head) != 1 && le.Uint16(head) != 2:
				return badZip("Invalid AES vendor version")
			case mode[0] < 1 || mode[0] > 3:
				return badZip("Invalid AES encryption strength")
			}
			method := take(2)
			if method == nil {
				return shortRead()
			}
			aesMethods = append(aesMethods, le.Uint16(method))
		case 0xa11e, 0xd935:
			if length < 2 {
				return badZip("Alignment extra field too short")
			}
			if take(length) == nil {
				return shortRead()
			}
		case 0x000a:
			if take(length) == nil {
				return shortRead()
			}
		default:
			if take(length) == nil {
				return badZip("Extra field content truncated")
			}
		}
	}

	for _, apply := range append(sizes, offsets...) {
		apply()
	}
	for _, method := range aesMethods {
		if f.aes || f.method != 99 {
			return badZip("AES extra field present without AES compression method (99)")
		}
		f.aes, f.method = true, method
	}
	original := crc32.ChecksumIEEE([]byte(f.name))
	for _, p := range paths {
		if le.Uint32(p) == original && utf8.Valid(p[4:]) {
			f.name = string(p[4:])
		}
	}
	return nil
}

// open checks the local header and returns the entry's decompressed bytes,
// unchecked. Unsupported methods fail on the first read, not here.
func (f *zipFile) open() (io.Reader, *Error) {
	// Rust seeks there, and a seek past the off_t range is EINVAL.
	if f.header > math.MaxInt64 {
		return nil, failf(ErrZip, "i/o error: Invalid argument (os error 22)")
	}
	b, err := block(f.data, f.header, 30, sigLocal, "ZipLocalEntryBlock", "Invalid local file header")
	if err != nil {
		return nil, err
	}
	start, carry := bits.Add64(f.header, 30+uint64(le.Uint16(b[26:]))+uint64(le.Uint16(b[28:])), 0)
	if carry != 0 {
		return nil, badZip("Local header end offset overflows u64")
	}
	end, carry := bits.Add64(start, f.csize, 0)
	if carry != 0 {
		return nil, badZip("File data end offset overflows u64")
	}
	if f.flags&1 != 0 {
		return nil, unsupported("Password required to decrypt file")
	}
	if f.aes {
		return nil, failf(ErrZip, "provided password is incorrect")
	}
	size := uint64(len(f.data))
	raw := bytes.NewReader(f.data[min(start, size):min(end, size)])
	switch f.method {
	case 0:
		return raw, nil
	case 8:
		return deflateReader{flate.NewReader(raw)}, nil
	case 12:
		return bzip2Reader{bzip2.NewReader(raw)}, nil
	}
	// shortcut: deflate64, lzma, zstd, xz and ppmd are not in the standard
	// library; add them if such a package turns up.
	return errReader{fmt.Errorf("compression method not supported: %d", f.method)}, nil
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

// deflateReader reports errors in flate2's words.
type deflateReader struct{ r io.Reader }

func (d deflateReader) Read(p []byte) (int, error) {
	n, err := d.r.Read(p)
	switch {
	case err == nil || err == io.EOF:
	case errors.Is(err, io.ErrUnexpectedEOF):
		err = errors.New("incomplete deflate stream")
	default:
		err = errors.New("corrupt deflate stream")
	}
	return n, err
}

// bzip2Reader reports errors in the words of the Rust bzip2 crate. Damaged
// streams agree on rejection, not always on which of the two checks fails first.
type bzip2Reader struct{ r io.Reader }

func (b bzip2Reader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	var invalid bzip2.StructuralError
	switch {
	case err == nil || err == io.EOF:
	case errors.Is(err, io.ErrUnexpectedEOF):
		err = errors.New("decompression not finished but EOF reached")
	case errors.As(err, &invalid) && slices.Contains(bzip2Header, string(invalid)):
		err = errors.New("bzip2: bz2 header missing")
	default:
		err = errors.New("bzip2: invalid data")
	}
	return n, err
}

var bzip2Header = []string{"bad magic value", "non-Huffman entropy encoding", "invalid compression level"}

var (
	errTooLarge = errors.New("File is larger than its declared uncompressed size")
	errChecksum = errors.New("Invalid checksum")
)

// limit is the declared size, clamped so that limit+1 does not overflow.
func (f *zipFile) limit() int64 { return int64(min(f.usize, math.MaxInt64-1)) }

// text reads a whole entry that must be UTF-8. The order of the three checks is
// the Rust one.
func (f *zipFile) text(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, f.limit()+1))
	switch {
	// Go can hand over the last bytes together with the error; flate2 cannot, so
	// an entry that already outgrew its size never gets to report it.
	case err != nil && int64(len(data)) <= f.limit():
		return "", err
	case !utf8.Valid(data):
		return "", errors.New("stream did not contain valid UTF-8")
	case int64(len(data)) > f.limit():
		return "", errTooLarge
	case crc32.ChecksumIEEE(data) != f.crc:
		return "", errChecksum
	}
	return string(data), nil
}

// checked streams an entry, failing once it outgrows its declared size or ends
// with the wrong checksum.
type checked struct {
	r    io.Reader
	f    *zipFile
	n    int64
	hash hash.Hash32
}

func (f *zipFile) checked(r io.Reader) *checked {
	return &checked{r: r, f: f, hash: crc32.NewIEEE()}
}

func (c *checked) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if c.n += int64(n); c.n > c.f.limit() {
		return 0, errTooLarge
	}
	c.hash.Write(p[:n])
	if err == io.EOF && n > 0 {
		err = nil
	}
	if err == io.EOF && c.hash.Sum32() != c.f.crc {
		err = errChecksum
	}
	return n, err
}
