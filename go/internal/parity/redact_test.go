package parity

import "regexp"

// The Go build does not quote a config file in a parse error, which the Rust
// build does: a line or a value may be an API key. redacted takes the excerpt
// and the values out of the oracle's output. The patterns cover plain text and
// JSON strings.
func redacted(s string) string {
	s = tomlExcerpt.ReplaceAllString(s, "$1")
	s = transportTag.ReplaceAllString(s, "$1")
	return quotedValue.ReplaceAllString(s, "$1")
}

var (
	transportTag = regexp.MustCompile(`(uses unknown transport) '[^']*'`)
	tomlExcerpt  = regexp.MustCompile(`(TOML parse error at line \d+, column \d+(?:\n|\\n)) *\|(?:\n|\\n) *\d+ \| (?:[^\n\\]|\\[^n])*(?:\n|\\n) *\|(?:[^\n\\]|\\[^n])*(?:\n|\\n)`)
	quotedValue  = regexp.MustCompile(`((?:invalid (?:type|value): (?:string|integer|boolean|floating point))|unknown variant)` +
		`(?: \\"(?:\\\\\\"|[^\\]|\\[^"])*?\\"| "(?:[^"\\]|\\.)*"| ` + "`[^`]*`)")
)
