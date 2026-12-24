package serdeyaml

import (
	"strings"
	"testing"
)

// What serde_yaml 0.9.34 (inside aghub-cli 2.44.3) makes of each document,
// written back in its style, or its error.
func TestParse(t *testing.T) {
	long := strings.Repeat("a", 1025)
	for _, c := range []struct{ in, want string }{
		{"", "<empty>"},
		{"# only\n", "<empty>"},
		{"---\n", "null\n"},
		{"a: b\n  c\n", "a: b c\n"},
		{"a: b #c\n", "a: b\n"},
		{"[a, b: c, ? d]", "- a\n- b: c\n- d: null\n"},
		{"{a, ? b : c, d: }", "a: null\nb: c\nd: null\n"},
		{"a:\n- b\n-\n  - c\n", "a:\n- b\n- - c\n"},
		{"a: >\n  b\n  c\n\n  d\n", "a: |\n  b c\n  d\n"},
		{"a: 'b''c\n\n  d'\n", "a: |-\n  b'c\n  d\n"},
		{"%TAG !e! !x-\n---\na: !e!y b\n", "a: !x-y b\n"},
		// A redefined anchor and the next new one share serde_yaml's number.
		{"- &x 1\n- &x 2\n- &y 3\n- *x\n", "- 1\n- 2\n- 3\n- 3\n"},
		{"a: b\n\t\n", "found a tab character that violates indentation at line 2 column 1, while scanning a plain scalar at line 1 column 4"},
		{": a\n", "did not find expected key, while parsing a block mapping"},
		{long + ": 1\n", "mapping values are not allowed in this context at line 1 column 1026"},
		{"b: 1\n" + long + ": 1\n", "could not find expected ':' at line 2 column 1026, while scanning a simple key at line 2 column 1"},
		{"a: 1\n---\nb: 2\n", "deserializing from YAML containing more than one document is not supported"},
		// The wrong value comes before the syntax error after it, and a control
		// character before both.
		{"a: 1\na: 2\n]", "duplicate entry with key \"a\""},
		{"a: 1\na: 2\n]\x01", "control characters are not allowed at position 11"},
		// The reader works in 16 KiB pieces, so not when it is far behind them.
		{"]" + strings.Repeat(" ", 20000) + "\x01", "did not find expected node content, while parsing a block node"},
		{strings.Repeat("[", 200), "recursion limit exceeded at line 1 column 129"},
		{strings.Repeat("[", 5_000_000), "recursion limit exceeded at line 1 column 129"}, // must not exhaust the stack
		{"{0.0: 1, -0.0: 2}", "duplicate entry with key 0.0"},
		{"! a", "!<%21> a\n"},
		{"&a [*a]", "recursion limit exceeded"},
	} {
		n, err := Parse(c.in)
		got := "<empty>"
		if err == nil && n != nil {
			got, err = Marshal(n)
		}
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%.40q: %q, want %q", c.in, got, c.want)
		}
	}
}

// Nested mapping keys once took exponential time.
func TestDeepKeys(t *testing.T) {
	if _, err := Parse(strings.Repeat("? ", 120) + "a\n"); err != nil {
		t.Error(err)
	}
}

// Messages of the Rust binary (aghub-cli 2.44.3).
func TestParseErrors(t *testing.T) {
	for in, want := range map[string]string{
		"a: 1\na: 2\nb: {c":     "duplicate entry with key \"a\"",
		"a: {K-0\n  r:\n":       "did not find expected ',' or '}' at line 2 column 4, while parsing a flow mapping at line 1 column 4",
		"\ta: 1":                "found character that cannot start any token, while scanning for the next token",
		"\"a\nb: c\"\nd: \"e\"": "deserializing from YAML containing more than one document is not supported",
	} {
		if _, err := Parse(in); err == nil || err.Error() != want {
			t.Errorf("%q: %v, want %s", in, err, want)
		}
	}
}
