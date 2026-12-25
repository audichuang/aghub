package audit

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// What names a secret: a variable, a JSON or YAML key, a header, a query
// parameter.
const secretName = `(?:[\w-]*(?:passw(?:or)?d|pwd|pass|secret|token|key|credential|session|signature|_auth)[\w-]*|authorization)["']?\s*[:=]\s*`

// The first group, when there is one, stays readable. A value that starts with
// $, < or { is a variable or a placeholder.
var secrets = sync.OnceValue(func() []*regexp.Regexp {
	var out []*regexp.Regexp
	for _, expr := range []string{
		`(cookie:\s*)[^"'\x60$<{]+`,
		// Quoted: the whole string, spaces and all.
		`(` + secretName + `")[^"$<{…][^"]*`,
		`(` + secretName + `')[^'$<{…][^']*`,
		`(` + secretName + `(?:(?:bearer|basic|token|digest)\s+)?)[^\s"'\x60,;&)}$<{…][^\s"'\x60,;&)}]*`,
		`(--?(?:password|passwd|pass|secret|token|api[_-]?key|access[_-]?key|key)[\s=]+["']?)[^\s"'$<{…=-][^\s"']*`,
		`((?:\s-u|--user|--proxy-user)[\s=]*["']?[^\s:"']*:)[^\s"'$<{…][^\s"']*`,
		`(sshpass\s+-p\s*["']?)[^\s"'$<{]+`,
		`(://[^/\s:@"']+:)[^/\s@"']+@`,
		`\b(?:sk|pk|rk)-[a-z0-9_-]{16,}|\bgh[pousr]_[a-z0-9]{16,}|\bgithub_pat_\w{20,}|\bAKIA[0-9A-Z]{16}|\bAIza[\w-]{30,}|\bxox[baprs]-[\w-]{10,}` +
			`|\beyJ[\w-]+\.[\w-]+\.[\w-]+|-----BEGIN [A-Z ]*PRIVATE KEY-----.*|[a-z0-9+_=]{32,}|[a-z0-9+/=]{80,}`,
	} {
		out = append(out, regexp.MustCompile(`(?i)`+expr))
	}
	return out
})

func mask(s string) string {
	for _, re := range secrets() {
		s = re.ReplaceAllString(s, "${1}…")
	}
	return s
}

const excerptRunes = 160

// excerpt is the part of line around byte at, secrets masked.
func excerpt(line string, at int) string {
	at = min(max(at, 0), len(line))
	// Cut before masking, or a megabyte line would be masked in full.
	from, to := max(0, at-2048), min(len(line), at+4096)
	window, at := line[from:to], at-from
	// The window is masked whole: a cut at "at" could separate a secret from the
	// name that gives it away. The masked head only says where to centre.
	runes := []rune(mask(window))
	start := max(0, min(len(runes), utf8.RuneCountInString(mask(window[:at])))-excerptRunes/3)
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
