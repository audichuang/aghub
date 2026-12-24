package logic

// Enough of the WHATWG URL parser for what the app asks of `new URL`; net/url
// reads many strings differently.

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type webURL struct {
	scheme, userinfo, host, port, path, query, fragment string
}

var schemePattern = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*):((?s).*)$`)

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
	special := u.scheme == "http" || u.scheme == "https"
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
	if i := strings.LastIndexByte(authority, '@'); i >= 0 {
		u.userinfo, authority = authority[:i], authority[i+1:]
	}
	u.host = authority
	if i := strings.LastIndexByte(authority, ':'); i >= 0 && i > strings.LastIndexByte(authority, ']') {
		u.host, u.port = authority[:i], authority[i+1:]
		if u.port != "" {
			if _, err := strconv.ParseUint(u.port, 10, 16); err != nil {
				return u, false
			}
		}
	}
	if special {
		if decoded, err := url.PathUnescape(u.host); err == nil {
			u.host = decoded
		}
	}
	forbidden := " <>^|[]"
	if strings.HasPrefix(u.host, "[") && strings.HasSuffix(u.host, "]") {
		forbidden = " <>^|"
	}
	if strings.ContainsAny(u.host, forbidden) || special && (u.host == "" || strings.Contains(u.host, "%")) {
		return u, false
	}
	if special {
		u.host = strings.ToLower(u.host)
		if u.scheme == "http" && u.port == "80" || u.scheme == "https" && u.port == "443" {
			u.port = ""
		}
	}
	return u, true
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
