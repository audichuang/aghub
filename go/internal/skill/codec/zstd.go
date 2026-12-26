package codec

import (
	"bytes"
	"errors"
	"io"
	"strings"

	"github.com/audichuang/aghub/go/internal/skill/codec/zstd"
)

// Zstd decodes the frames of zip method 93.
func Zstd(data []byte, max int) ([]byte, error) {
	in := &shortReader{r: bytes.NewReader(data)}
	out, err := io.ReadAll(io.LimitReader(zstd.NewReader(in), int64(max)+1))
	if err == nil {
		return out, nil
	}
	if in.short {
		return nil, errors.New("incomplete frame")
	}
	for _, m := range [][2]string{
		{"invalid magic number", "Unknown frame descriptor"},
		{"reserved bit set", "Unsupported frame parameter"},
		{"windowSize too large", "Frame requires too much memory for decoding"},
		{"dictionaries are not supported", "Dictionary mismatch"},
		{"missing literals Huffman tree", "Dictionary is corrupted"},
		{"block exceeds output buffer", "Destination buffer is too small"},
		{"sequence header cut short", "Src size is incorrect"},
		{"invalid checksum", "Restored data doesn't match checksum"},
	} {
		if strings.Contains(err.Error(), m[0]) {
			return nil, errors.New(m[1])
		}
	}
	return nil, errors.New("Data corruption detected")
}

// shortReader notes that a read wanted more than there was.
type shortReader struct {
	r     *bytes.Reader
	short bool
}

func (s *shortReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.short = s.short || n < len(p)
	return n, err
}
