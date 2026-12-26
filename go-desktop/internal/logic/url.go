package logic

// Enough of the WHATWG URL parser for what the app asks of `new URL`; net/url
// reads many strings differently.

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type webURL struct {
	scheme, userinfo, host, port, path, query, fragment string
}

var schemePattern = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*):((?s).*)$`)

// The schemes whose host is a domain or an address, with their default port.
var specialPorts = map[string]string{"ftp": "21", "http": "80", "https": "443", "ws": "80", "wss": "443"}

// parseURL reports false where `new URL(raw)` would throw.
func parseURL(raw string) (u webURL, ok bool) {
	raw = strings.TrimFunc(raw, func(r rune) bool { return r <= ' ' })
	raw = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(raw)
	m := schemePattern.FindStringSubmatch(raw)
	if m == nil {
		return u, false
	}
	u.scheme = strings.ToLower(m[1])
	rest, fragment, _ := strings.Cut(m[2], "#")
	rest, query, _ := strings.Cut(rest, "?")
	u.query, u.fragment = query, fragment
	defaultPort, special := specialPorts[u.scheme]
	if special {
		rest = strings.ReplaceAll(rest, "\\", "/")
		rest = "//" + strings.TrimLeft(rest, "/")
	}
	authority, found := strings.CutPrefix(rest, "//")
	if !found {
		u.path = rest
		return u, true
	}
	if i := strings.IndexByte(authority, '/'); i >= 0 {
		authority, u.path = authority[:i], authority[i:]
	}
	at := strings.LastIndexByte(authority, '@')
	if at >= 0 {
		u.userinfo, authority = authority[:at], authority[at+1:]
	}
	u.host = authority
	colon := strings.LastIndexByte(authority, ':')
	if colon > strings.LastIndexByte(authority, ']') {
		u.host, u.port = authority[:colon], authority[colon+1:]
		if u.port != "" {
			n, err := strconv.ParseUint(u.port, 10, 16)
			if err != nil {
				return u, false
			}
			u.port = strconv.FormatUint(n, 10)
		}
	}
	// Credentials or a port need somebody to give them to.
	if u.host == "" && (at >= 0 || colon >= 0) {
		return u, false
	}
	switch {
	case strings.HasPrefix(u.host, "["):
		inner, closed := strings.CutSuffix(u.host[1:], "]")
		addr, err := netip.ParseAddr(inner)
		if !closed || err != nil || !addr.Is6() || addr.Zone() != "" {
			return u, false
		}
		// shortcut: an IPv4-mapped address keeps its dotted tail, which
		// WHATWG writes in hex; convert when something compares such hosts.
		u.host = "[" + addr.String() + "]"
	case special:
		if decoded, err := url.PathUnescape(u.host); err == nil {
			u.host = decoded
		}
		// shortcut: no IDNA, so a non-ASCII host stays as written; add
		// x/net/idna when one has to equal its punycode form.
		u.host = strings.ToLower(u.host)
		if u.host == "" || strings.ContainsFunc(u.host, forbiddenInDomain) {
			return u, false
		}
		var valid bool
		if u.host, valid = ipv4Host(u.host); !valid {
			return u, false
		}
	case strings.ContainsAny(u.host, "\x00 :<>[]^|\\"):
		return u, false
	}
	if special && u.port == defaultPort {
		u.port = ""
	}
	return u, true
}

func forbiddenInDomain(r rune) bool {
	return r <= ' ' || r == 0x7F || r == 0xFFFD || strings.ContainsRune(`#%/:<>?@[\]^|`, r)
}

// ipv4Number reads one part of an address: decimal, 0x hex or 0-led octal.
func ipv4Number(s string) (uint64, bool) {
	base := 10
	switch {
	case s == "":
		return 0, false
	case len(s) >= 2 && (s[:2] == "0x" || s[:2] == "0X"):
		if s, base = s[2:], 16; s == "" {
			return 0, true
		}
	case len(s) >= 2 && s[0] == '0':
		s, base = s[1:], 8
	}
	n, err := strconv.ParseUint(s, base, 64)
	return n, err == nil
}

// ipv4Host is WHATWG's rule that a host ending in a number is an IPv4 address:
// it is rewritten dotted, or the URL is invalid (1.2.3.999).
func ipv4Host(host string) (string, bool) {
	parts := strings.Split(host, ".")
	if len(parts) > 1 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	last := parts[len(parts)-1]
	digits := last != "" && strings.Trim(last, "0123456789") == ""
	if _, number := ipv4Number(last); !digits && !number {
		return host, true
	}
	if len(parts) > 4 {
		return "", false
	}
	var addr uint64
	for i, part := range parts {
		n, ok := ipv4Number(part)
		switch {
		case !ok:
			return "", false
		case i < len(parts)-1:
			if n > 255 {
				return "", false
			}
			addr |= n << (8 * (3 - i))
		case n >= 1<<(8*(5-len(parts))):
			return "", false
		default:
			addr |= n
		}
	}
	return fmt.Sprintf("%d.%d.%d.%d", byte(addr>>24), byte(addr>>16), byte(addr>>8), byte(addr)), true
}

// formDecode is URLSearchParams' decoding: a broken escape stays as written.
func formDecode(s string) string {
	s = strings.ReplaceAll(s, "+", " ")
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return strings.ToValidUTF8(b.String(), "\uFFFD")
}

// param is searchParams.get(name), "" when absent.
func (u webURL) param(name string) string {
	for pair := range strings.SplitSeq(u.query, "&") {
		key, value, _ := strings.Cut(pair, "=")
		if pair != "" && formDecode(key) == name {
			return formDecode(value)
		}
	}
	return ""
}
