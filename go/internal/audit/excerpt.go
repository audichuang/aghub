package audit

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

var secrets = sync.OnceValue(func() *regexp.Regexp {
	// The first group, when there is one, stays readable.
	return regexp.MustCompile(`(?i)((?:password|passwd|secret|token|api[_-]?key|authorization)["']?\s*[:=]\s*["']?(?:bearer\s+|token\s+)?)[^\s"'\x60,;)}\$<]{6,}` +
		`|(://[^/\s:@"']+:)[^/\s@"']+@` +
		`|\b(?:sk|pk|rk)-[a-z0-9_-]{16,}|\bgh[pousr]_[a-z0-9]{16,}|\bgithub_pat_\w{20,}|\bAKIA[0-9A-Z]{16}|\bAIza[\w-]{30,}|\bxox[baprs]-[\w-]{10,}` +
		`|\beyJ[\w-]+\.[\w-]+\.[\w-]+|-----BEGIN [A-Z ]*PRIVATE KEY-----.*|[a-z0-9+_=]{32,}|[a-z0-9+/=]{80,}`)
})

const excerptRunes = 160

// excerpt is the part of line around byte at, secrets masked.
func excerpt(line string, at int) string {
	at = min(max(at, 0), len(line))
	// Cut before masking, or a megabyte line would be masked in full.
	from, to := max(0, at-2048), min(len(line), at+4096)
	window, at := line[from:to], at-from
	head := secrets().ReplaceAllString(window[:at], "${1}${2}…")
	all := head + secrets().ReplaceAllString(window[at:], "${1}${2}…")
	runes := []rune(all)
	start := max(0, utf8.RuneCountInString(head)-excerptRunes/3)
	end := min(len(runes), start+excerptRunes)
	out := clean(strings.TrimSpace(string(runes[start:end])))
	if start > 0 {
		out = "…" + out
	}
	if end < len(runes) {
		out += "…"
	}
	return out
}

// Printable is s with control and invisible characters spelled out.
func Printable(s string) string { return clean(s) }

// clean makes skill content safe to print: a terminal escape or a direction
// override in a file name or a line must not reach the screen.
func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t':
			b.WriteByte(' ')
		case unicode.IsPrint(r):
			b.WriteRune(r)
		default:
			fmt.Fprintf(&b, "<U+%04X>", r)
		}
	}
	return b.String()
}
