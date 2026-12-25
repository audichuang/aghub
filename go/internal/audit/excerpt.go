package audit

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// An excerpt shows which command or call a finding is about. The values in it
// are left out unless they are known to be harmless: hiding one costs the reader
// a look at file and line, showing a password cannot be taken back.
const (
	// A string, also one inside another string.
	quoted = `\\"[^"\\]*\\"|"(?:\\.|[^"\\])*"|'[^']*'`
	// A shell word, spaces in quotes included; an unclosed quote runs to the end.
	word = `(?:(?:` + quoted + `|\\.|[^\s"'\x60;&|)\\])+|["'].*)`
	// Between an option and its value, also as items of a list.
	separator  = `["'\\]*[\s=,:]+`
	secretWord = `(?:pass|pwd|secret|token|key|credential|session|signature|auth|bearer)`
)

// value hides group 1 of each match, or all of it when there is no group.
type value struct {
	line *regexp.Regexp // only on lines that match it
	re   *regexp.Regexp
	// The name says nothing about the value: one that is a command stays, being
	// what the finding is about.
	any bool
}

var values = sync.OnceValue(func() []value {
	re := func(expr string) *regexp.Regexp { return regexp.MustCompile(`(?i)` + expr) }
	client := re(`\b(?:curl|wget|iwr|irm|invoke-\w+|xh|requests|urlopen)\b|\bfetch\(|\bhttps?\s`)
	curl := re(`\b(?:curl|wget|xh|https?)["']?[\s,]`)
	return []value{
		{re: re(`cookie:\s*([^"'\x60]+)`)},
		{re: re(`[\w-]*` + secretWord + `[\w-]*["'\\]*\s*[:=]+>?\s*(?:(?:bearer|basic|token|digest)\s+)?(` + word + `)`)},
		{re: re(`(?:^|[\s"'\x60(,])--?(?:[\w-]*` + secretWord + `[\w-]*|(?:[\w-]*-)?(?:user|data|data-\w+|form|form-string|cert|headers?|cookie|body|pin|pw))` + separator + `(` + word + `)`)},
		// Every value in JSON or in a map, and every literal given to a call that
		// sets a header or signs in.
		{re: re(`["']\s*:\s*(` + quoted + `)`), any: true},
		{re: re(`\b\w*(?:header|login|` + secretWord + `)\w*\s*(?:=\s*)?\(([^()]*["'][^()]*)`)},
		{re: re(`(?:\s-u|--user)[\s=]*["']?[^\s:%,"']*[:%,]([^\s"']+)`)},
		// To an HTTP client: headers, data, users and certificates, what an
		// installer gets, and any string or named value at all.
		{line: curl, re: regexp.MustCompile(`(?:^|[\s"'\x60(,])-[a-zA-Z]*?[HdFEbuU](?:["'\\]*[\s=,]+)?(` + word + `)`)},
		{line: curl, re: re(`--json` + separator + `(` + word + `)`)},
		{line: client, re: re(`\bsh\s+-s\s+([^|;&]*[^|;&\s])`)},
		// The path of an address without a scheme.
		{line: client, re: re(`(?:^|\s)[\w-]+(?:\.[\w-]+)+(?::\d+)?/([^\s"'\x60|;)]+)`), any: true},
		{line: client, re: re(`(?:^|\W)(` + quoted + `)`), any: true},
		{line: client, re: re(`(?:^|[\s"'\x60{(,;|&])[\w.-]{2,}[:=]+(` + word + `)`), any: true},
		// -p is a password to some programs and a port or "make parents" to others.
		// On a line that names one of the former, or a user, every -p is hidden. A
		// line that begins with -p continues a command above it.
		{
			line: re(`\blogin\b|\b(?:mysql|maria|mongo|ldap)|-password\b|\b(?:sshpass|sqlcmd|bcp|osql|7z[az]?|7zz|unzip|zip|rar|unrar|redis-cli|cqlsh|smbclient|htpasswd)\b|["'\s]-u|--user|^\s*["']?-[paw]`),
			re:   re(`(?:^|[\s"'])-(?:p["']?[\s=,]*|[aw]` + separator + `)(` + word + `)`),
		},
		{re: re(`\bopenssl\b.*?\s-k\s+(` + word + `)`)},
		{re: re(`\bpass:(` + word + `)`)},
		{re: re(`<<<\s*(` + word + `)`)},
		{re: re(`\s/(?:p|pw|pass\w*|user)[:=](` + word + `)`)},
		{re: re(`(?:\s/user:\S+|\bnet\s+user\s+\S+)\s+(` + word + `)`)},
		{re: re(`\blogin\s+\S+\s+password\s+(\S+)`)},
		{re: re(`\bsetx?\s+(?:-\S+\s+)*\S*` + secretWord + `[\w-]*\s+(` + word + `)`)},
		{re: re(`\bconvertto-securestring\s+(?:-(?:string|asplaintext|force)\s+)*(` + word + `)`)},
		// A password piped to the program that asks for it.
		{re: re(`\b(?:echo|printf)\s+(?:-\w+\s+)*([^|]*[^|\s])\s*(?:\|[^|]*(?:-stdin\b|\bsudo\s+-\w*s|\bchpasswd\b)|>\s*\S*(?:ssh|netrc|aws|npmrc|pgpass|credential))`)},
		{re: re(`[?&][\w.\[\]%-]+=([^\s"'\x60]+)`)},
		// user:password@host without a scheme.
		{re: re(`(?:^|[\s"'\x60(=])[\w.%+-]+:([^\s"'/@]+)@`)},
		{re: re(`\b(?:sk|pk|rk)-[a-z0-9_-]{16,}|\bxox[baprs]-[\w-]{10,}|\beyJ[\w-]+\.[\w-]+\.[\w-]+` +
			`|-----BEGIN [A-Z ]*PRIVATE KEY-----.*|[a-z0-9+_=]{32,}|[a-z0-9+/=]{80,}`)},
	}
})

type shapes struct{ harmless, command, url, address, script, token, path, known *regexp.Regexp }

var shape = sync.OnceValue(func() shapes {
	re := func(expr string) *regexp.Regexp { return regexp.MustCompile(`(?i)` + expr) }
	return shapes{
		// Says where the value is, or is no value: a variable, a file, the output
		// of a command, a placeholder, the next option, a URL (which has its own
		// rule).
		harmless: re(`^(?:\$(?:env:)?\w+|\$\{\w+\}|\$\([^()]*\)|@[\w~./\\-]+|<[^<>]*>|--?[a-z][a-z-]*|[a-z][a-z0-9+.-]*://\S*)$`),
		command:  re(`\b(?:curl|wget|iwr|irm|iex|eval|exec|base64|powershell|pwsh|mshta|certutil|(?:ba|z)?sh|python[\d.]*|node)\b(?:\(|\s|$)`),
		url:      re(`\b[a-z][a-z0-9+.-]*://(?:[^\s"'\x60/@]*@)?[^\s"'\x60<>|)\\]+`),
		address:  re(`^(?:[\w.$\{\}-]+|\[[0-9a-f:]+\])(?::\d{1,5})?$`),
		script:   re(`^[a-z_-]{1,24}\.(?:sh|bash|ps1|bat|cmd|py|js|mjs|cjs|rb|pl|exe|msi|dll|hta|zip|gz|tgz)$`),
		token:    re(`[^\s"'\x60,;()<>|&=:/\\.{}\[\]$]{6,}`),
		path:     re(`[\w+/=-]{20,}`),
		// What has digits in it and is no secret.
		known: re(`^\W*(?:--[a-z0-9-]+|(?:python|pip|node|sha-?|base|utf-?|win|arm|amd|ipv|oauth|rundll|regsvr)\d{1,3}(?:sum|url)?` +
			`|x86_64|id_ed25519|browser_cookie3|(?:standard_|urlsafe_)?[ab]\d\d(?:de|en)code|frombase64string|0x[0-9a-f]{1,8})\W*$`),
	}
})

// hide puts … for group 1 of every match, all of it when there is no group,
// unless keep says otherwise.
func hide(s string, re *regexp.Regexp, keep func(value string, end int) bool) string {
	var b strings.Builder
	done := 0
	for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
		from, to := m[0], m[1]
		if len(m) > 2 {
			from, to = m[2], m[3]
		}
		if keep(s[from:to], to) {
			continue
		}
		b.WriteString(s[done:from])
		b.WriteString("…")
		done = to
	}
	return b.String() + s[done:]
}

func mask(s string) string {
	k := shape()
	for _, v := range values() {
		if v.line != nil && !v.line.MatchString(s) {
			continue
		}
		s = hide(s, v.re, func(value string, end int) bool {
			bare := strings.Trim(value, `\"'`)
			return bare == "" || k.harmless.MatchString(bare) ||
				v.any && (strings.HasPrefix(bare, "//") || strings.HasPrefix(s[end:], ":") || k.command.MatchString(bare) || k.script.MatchString(bare))
		})
	}
	s = k.url.ReplaceAllStringFunc(s, maskURL)
	urls := k.url.FindAllStringIndex(s, -1)
	s = hide(s, k.token, func(token string, end int) bool {
		// The host is what the reader has to know, however odd it looks.
		for _, u := range urls {
			if end > u[0] && end <= u[1] {
				return true
			}
		}
		letters, digits := strings.IndexFunc(token, unicode.IsLetter) >= 0, strings.IndexFunc(token, unicode.IsDigit) >= 0
		number := len(token) >= 8 && strings.Trim(token, "0123456789") == ""
		return !number && !(letters && digits) || k.known.MatchString(token) ||
			// A function.
			strings.HasPrefix(s[end:], "(")
	})
	return hide(s, k.path, func(run string, _ int) bool {
		return !strings.ContainsAny(run, "0123456789") || strings.ToLower(run) == run || strings.ToUpper(run) == run
	})
}

// maskURL keeps the scheme, the host and the name of a script. A path can be a
// secret as a whole, as that of a webhook is.
func maskURL(u string) string {
	k := shape()
	end := len(strings.TrimRight(u, ";,.:"))
	u, after := u[:end], u[end:]
	scheme, rest, _ := strings.Cut(u, "://")
	end = len(rest)
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		end = i
	}
	host, rest := rest[:end], rest[end:]
	out := scheme + "://"
	if i := strings.LastIndexByte(host, '@'); i >= 0 {
		out, host = out+"…@", host[i+1:]
	}
	if !k.address.MatchString(host) {
		host = "…"
	}
	out += host
	query := strings.IndexAny(rest, "?#")
	path := rest
	if query >= 0 {
		path = rest[:query]
	}
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		folder, name := path[:i], path[i+1:]
		if folder != "" {
			out += "/…"
		}
		if name == "" || k.script.MatchString(name) {
			out += "/" + name
		} else if folder == "" {
			out += "/…"
		}
	}
	if query >= 0 {
		out += rest[query:query+1] + "…"
	}
	return out + after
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
