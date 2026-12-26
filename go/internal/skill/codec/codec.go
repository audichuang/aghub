// Package codec decodes the zip compression methods that the standard library
// lacks, or treats differently from the decoders in the Rust binary. A damaged
// entry must fail (or pass) here exactly as it does there, with the same words.
//
// Every decoder works on a whole entry and stops once it has more than max
// bytes, which is enough for the caller to see that the entry is too large.
//
// shortcut: an entry is held in memory while the Rust decoders stream; revisit
// if a .skill ever carries entries too large for that.
package codec

import (
	"encoding/binary"
	"errors"
	"slices"
)

var (
	le = binary.LittleEndian
	be = binary.BigEndian
)

// errShort is Rust's error for a read_exact that hits the end of the input.
var errShort = errors.New("failed to fill whole buffer")

// fail unwinds to the catch of the decoder's entry point.
type fail struct{ err error }

func throw(message string) { panic(fail{errors.New(message)}) }

// catch reports a failure. Damaged input that breaks a decoder's own invariants
// shows up as a runtime panic, which becomes the fallback message.
func catch(err *error, fallback string) {
	switch r := recover().(type) {
	case nil:
	case fail:
		*err = r.err
	default:
		*err = errors.New(fallback)
	}
}

// input is a byte source whose reads fail the way Rust's read_exact does.
type input struct {
	data []byte
	pos  int
}

func (in *input) take(n int) []byte {
	if n > len(in.data)-in.pos {
		panic(fail{errShort})
	}
	in.pos += n
	return in.data[in.pos-n : in.pos]
}

func (in *input) byte() byte { return in.take(1)[0] }

// repeat appends n bytes starting back bytes before the end of out.
func repeat(out []byte, back, n int) []byte {
	from := len(out) - back
	if n <= back {
		return append(out, out[from:from+n]...)
	}
	out = slices.Grow(out, n)
	for i := range n {
		out = append(out, out[from+i])
	}
	return out
}
