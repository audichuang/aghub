package git

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// The subset of the WHATWG URL parser (Rust `url` crate) that decides how a
// source is classified and rewritten; net/url differs on most of these shapes.
// Error texts are url::ParseError's, since they reach users.
var (
	errRelativeURL = errors.New("relative URL without a base")
	errEmptyHost   = errors.New("empty host")
	errPort        = errors.New("invalid port number")
	errIPv4        = errors.New("invalid IPv4 address")
	errIPv6        = errors.New("invalid IPv6 address")
	errDomain      = errors.New("invalid domain character")
)

type webURL struct {
	scheme, username, password, host, port, path, query, fragment string
	hasHost, hasQuery, hasFragment                                bool
}

var defaultPorts = map[string]string{"ftp": "21", "file": "", "http": "80", "https": "443", "ws": "80", "wss": "443"}

func isAlpha(c byte) bool { return 'a' <= c|0x20 && c|0x20 <= 'z' }

func validScheme(s string) bool {
	if s == "" || !isAlpha(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !isAlpha(c) && !('0' <= c && c <= '9') && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// percentEncode escapes C0 controls, non-ASCII and every byte in set.
func percentEncode(s, set string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c >= 0x7f || strings.IndexByte(set, c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func percentDecode(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b = append(b, byte(v))
				i += 2
				continue
			}
		}
		b = append(b, s[i])
	}
	return string(b)
}

const (
	setPath        = " \"<>`#?{}"
	setPathSegment = setPath + "/%\\"
	setUserinfo    = setPath + "/:;=@[\\]^|"
)

func parseWebURL(input string) (webURL, error) {
	var u webURL
	s := strings.TrimFunc(input, func(r rune) bool { return r <= 0x20 })
	s = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(s)
	scheme, rest, ok := strings.Cut(s, ":")
	if !ok || !validScheme(scheme) {
		return u, errRelativeURL
	}
	u.scheme = asciiLower(scheme)
	_, special := defaultPorts[u.scheme]

	rest, u.fragment, u.hasFragment = strings.Cut(rest, "#")
	// '#' and '?' end the authority and the path alike, so splitting them off
	// first is equivalent to the state machine.
	rest, u.query, u.hasQuery = strings.Cut(rest, "?")
	u.fragment = percentEncode(u.fragment, " \"<>`")
	if special {
		u.query = percentEncode(u.query, " \"#<>'")
		rest = strings.ReplaceAll(rest, "\\", "/")
	} else {
		u.query = percentEncode(u.query, " \"#<>")
	}

	var authority string
	hasAuthority := false
	switch {
	case special && u.scheme != "file":
		authority, hasAuthority = strings.TrimLeft(rest, "/"), true
	case strings.HasPrefix(rest, "//"):
		authority, hasAuthority = rest[2:], true
	case !special && !strings.HasPrefix(rest, "/"):
		u.path = percentEncode(rest, "")
		return u, nil
	default:
		u.path = normalizePath(rest)
		return u, nil
	}
	path := ""
	if hasAuthority {
		if i := strings.IndexByte(authority, '/'); i >= 0 {
			authority, path = authority[:i], authority[i:]
		}
		if err := u.parseAuthority(authority, special); err != nil {
			return webURL{}, err
		}
	}
	if path == "" && special {
		path = "/"
	}
	if path != "" {
		u.path = normalizePath(path)
	}
	return u, nil
}

func (u *webURL) parseAuthority(authority string, special bool) error {
	hostport := authority
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		user, pass, _ := strings.Cut(authority[:at], ":")
		u.username, u.password = percentEncode(user, setUserinfo), percentEncode(pass, setUserinfo)
		hostport = authority[at+1:]
		if hostport == "" {
			return errEmptyHost
		}
	}
	u.hasHost = true
	var port string
	if strings.HasPrefix(hostport, "[") {
		end := strings.IndexByte(hostport, ']')
		if end < 0 {
			return errIPv6
		}
		addr, err := netip.ParseAddr(hostport[1:end])
		if err != nil || !addr.Is6() || addr.Zone() != "" {
			return errIPv6
		}
		u.host = "[" + addr.String() + "]"
		if tail := hostport[end+1:]; tail != "" {
			if tail[0] != ':' {
				return errPort
			}
			port = tail[1:]
		}
	} else {
		var host string
		var hasPort bool
		host, port, hasPort = strings.Cut(hostport, ":")
		if host == "" && (hasPort || (special && u.scheme != "file")) {
			return errEmptyHost
		}
		if special {
			// shortcut: no IDNA/punycode (needs a third-party module), add it if
			// non-ASCII http hosts ever matter.
			host = strings.ToLower(percentDecode(host))
			if strings.IndexFunc(host, func(r rune) bool {
				return r <= 0x20 || r == 0x7f || strings.ContainsRune("#%/:<>?@[\\]^|", r)
			}) >= 0 {
				return errDomain
			}
			v4, err := parseIPv4(host)
			if err != nil {
				return err
			}
			u.host = v4
		} else {
			if strings.ContainsAny(host, "\x00\t\n\r #/:<>?@[\\]^|") {
				return errDomain
			}
			u.host = percentEncode(host, "")
		}
	}
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return errPort
		}
		if p := strconv.FormatUint(n, 10); p != defaultPorts[u.scheme] {
			u.port = p
		}
	}
	return nil
}

// parseIPv4 returns host unchanged unless its last label is a number, in which
// case the whole host must be an IPv4 address (WHATWG "ends in a number").
func parseIPv4(host string) (string, error) {
	labels := strings.Split(host, ".")
	if len(labels) > 1 && labels[len(labels)-1] == "" {
		labels = labels[:len(labels)-1]
	}
	number := func(s string) (uint64, bool) {
		base := 10
		switch {
		case strings.HasPrefix(s, "0x"):
			s, base = s[2:], 16
			if s == "" {
				return 0, true
			}
		case len(s) > 1 && s[0] == '0':
			s, base = s[1:], 8
		}
		v, err := strconv.ParseUint(s, base, 64)
		return v, err == nil
	}
	last := labels[len(labels)-1]
	if _, ok := number(last); !ok && (last == "" || strings.Trim(last, "0123456789") != "") {
		return host, nil
	}
	if len(labels) > 4 {
		return "", errIPv4
	}
	var addr uint64
	for i, l := range labels {
		v, ok := number(l)
		limit := uint64(255)
		if i == len(labels)-1 {
			limit = 1<<(8*(5-len(labels))) - 1
		}
		if l == "" || !ok || v > limit {
			return "", errIPv4
		}
		if i == len(labels)-1 {
			addr += v
		} else {
			addr += v << (8 * (3 - i))
		}
	}
	return netip.AddrFrom4([4]byte{byte(addr >> 24), byte(addr >> 16), byte(addr >> 8), byte(addr)}).String(), nil
}

// normalizePath resolves dot segments and percent-encodes; path starts with '/'.
func normalizePath(path string) string {
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	var out []string
	for i, seg := range segments {
		last := i == len(segments)-1
		switch strings.ReplaceAll(asciiLower(seg), "%2e", ".") {
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			if last {
				out = append(out, "")
			}
		case ".":
			if last {
				out = append(out, "")
			}
		default:
			out = append(out, percentEncode(seg, setPath))
		}
	}
	return "/" + strings.Join(out, "/")
}

func (u webURL) String() string {
	var b strings.Builder
	b.WriteString(u.scheme + ":")
	if u.hasHost {
		b.WriteString("//")
		if u.username != "" || u.password != "" {
			b.WriteString(u.username)
			if u.password != "" {
				b.WriteString(":" + u.password)
			}
			b.WriteString("@")
		}
		b.WriteString(u.host)
		if u.port != "" {
			b.WriteString(":" + u.port)
		}
	}
	b.WriteString(u.path)
	if u.hasQuery {
		b.WriteString("?" + u.query)
	}
	if u.hasFragment {
		b.WriteString("#" + u.fragment)
	}
	return b.String()
}
