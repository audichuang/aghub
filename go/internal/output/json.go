// Package output renders results byte for byte like the Rust CLI.
package output

import (
	"bytes"
	"encoding/json"
	"io"
)

// Marshal is serde_json::to_string_pretty: 2-space indent, no HTML escaping.
// Key order is struct field order (maps come out sorted). Slices must be
// non-nil to print [] rather than null.
//
// shortcut: whole floats print as 1, serde_json prints 1.0; no view has floats.
func Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return unescapeSeparators(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}

// unescapeSeparators turns the \u2028 and \u2029 escapes encoding/json always
// writes back into the raw characters serde_json writes.
func unescapeSeparators(in []byte) []byte {
	if !bytes.Contains(in, []byte(`\u202`)) {
		return in
	}
	out := make([]byte, 0, len(in))
	for i := 0; i < len(in); i++ {
		if in[i] != '\\' {
			out = append(out, in[i])
			continue
		}
		switch esc := string(in[i:min(i+6, len(in))]); esc {
		case `\u2028`:
			out, i = append(out, "\u2028"...), i+5
		case `\u2029`:
			out, i = append(out, "\u2029"...), i+5
		default: // keep the pair, so an escaped backslash is never re-read
			out = append(out, in[i], in[i+1])
			i++
		}
	}
	return out
}

// JSON prints v pretty, followed by a newline.
func JSON(w io.Writer, v any) error {
	text, err := Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(text, '\n'))
	return err
}
