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

// An option's value: after a space, an equals sign or, in a list of arguments,
// a comma. In quotes it may hold spaces.
const (
	separator = `["']?[\s=,]+`
	argument  = `(?:"[^"$<{…-][^"]*|'[^'<{…-][^']*|[^\s"'$<{…=-][^\s"'\x60;&|)]*)`
)

// The groups, when there are any, stay readable. A value that starts with
// $, < or { is a variable or a placeholder.
var secrets = sync.OnceValue(func() []*regexp.Regexp {
	var out []*regexp.Regexp
	for _, expr := range []string{
		`(cookie:\s*)[^"'\x60$<{]+`,
		// Quoted: the whole string, spaces and all.
		`(` + secretName + `")[^"$<{…][^"]*`,
		`(` + secretName + `')[^'$<{…][^']*`,
		`(` + secretName + `(?:(?:bearer|basic|token|digest)\s+)?)[^\s"'\x60,;&)}$<{…][^\s"'\x60,;&)}]*`,
		`((?:^|[\s"'\x60(,])--?[\w-]*(?:passw(?:or)?d|passphrase|pass|pwd|secret|token|key)` + separator + `)` + argument,
		`((?:\s-u|--user|--proxy-user)[\s=]*["']?[^\s:%"']*[:%])[^\s"'$<{…][^\s"']*`,
		`(\bpass:)[^\s"'$<{…][^\s"']*`,
		`(<<<\s*|/user:\S+\s+)` + argument,
		`((?:\s-b|--cookie)[\s=]*["']?)[^\s"'$<{…=]+=[^\s"']*`,
		// A password piped to the program that asks for it.
		`(\b(?:echo|printf)\s+(?:-\w+\s+)*)[^|$]*[^|$\s](\s*\|[^|]*(?:-stdin\b|\bsudo\s+-\w*s|\bchpasswd\b))`,
		`(://[^/\s:@"']+:)[^/\s@"']+@`,
		`\b(?:sk|pk|rk)-[a-z0-9_-]{16,}|\bgh[pousr]_[a-z0-9]{16,}|\bgithub_pat_\w{20,}|\bAKIA[0-9A-Z]{16}|\bAIza[\w-]{30,}|\bxox[baprs]-[\w-]{10,}` +
			`|\beyJ[\w-]+\.[\w-]+\.[\w-]+|-----BEGIN [A-Z ]*PRIVATE KEY-----.*|[a-z0-9+_=]{32,}|[a-z0-9+/=]{80,}`,
	} {
		out = append(out, regexp.MustCompile(`(?i)`+expr))
	}
	return out
})

// -p is a password to some programs and a port or "make parents" to others. On
// a line that names one of the former, or a user, every -p is masked: hiding a
// port costs nothing. A line that begins with -p continues a command above it.
var (
	takesPassword = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`(?i)\blogin\b|\b(?:mysql|maria|mongo|ldap)|\b(?:sshpass|sqlcmd|bcp|osql|7z[az]?|7zz|unzip|zip|rar|unrar|redis-cli|cqlsh|smbclient|htpasswd)\b|["'\s]-u|--user|^\s*["']?-[paw]`)
	})
	shortPassword = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`(?i)((?:^|[\s"'])-(?:p["']?[\s=,]*|[aw]` + separator + `))` + argument)
	})
)

func mask(s string) string {
	if takesPassword().MatchString(s) {
		s = shortPassword().ReplaceAllString(s, "${1}…")
	}
	for _, re := range secrets() {
		s = re.ReplaceAllString(s, "${1}…${2}")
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
