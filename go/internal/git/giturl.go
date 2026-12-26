package git

import (
	"errors"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The part of gix-url that source resolution observes: scp-like locations,
// remote helpers and the URL shapes the WHATWG parser rejects or leaves to git.
type gitURL struct {
	scheme         string // kept as typed: only the lowercase spellings are built-in
	user, password *string
	host, port     string // "" = none
	path           string // percent-decoded
	encodedPath    string // the typed spelling, when it held escapes
	helper         bool   // serialized as <scheme>::<path>
	alternative    bool   // scp or local spelling, serialized back as such
}

var errGitURL = errors.New("invalid git url")

const gitURLMaxLen = 1024

func (u gitURL) isFile() bool { return !u.helper && u.scheme == "file" }

func parseGitURL(input string) (gitURL, error) {
	if end := strings.Index(input, "::"); end >= 0 && isHelperName(input[:end]) {
		return gitURL{scheme: input[:end], path: input[end+2:], helper: true}, nil
	}
	if scheme, rest, ok := strings.Cut(input, "://"); ok {
		if scheme == "file" {
			// Callers only ever ask whether it is a file.
			return gitURL{scheme: "file", path: rest}, nil
		}
		return parseGitSchemeURL(input, scheme, rest)
	}
	colon := strings.IndexByte(input, ':')
	if strings.HasPrefix(input, "[") {
		if end := strings.IndexByte(input, ']'); end >= 0 {
			if colon = strings.IndexByte(input[end+1:], ':'); colon >= 0 {
				colon += end + 1
			}
		}
	}
	// gix takes any one character before ':' as a Windows drive, not only a letter.
	_, first := utf8.DecodeRuneInString(input)
	if colon >= 0 && !strings.Contains(input[:colon], "/") &&
		!(runtime.GOOS == "windows" && colon > 0 && colon == first) {
		return parseSCP(input[:colon], input[colon+1:])
	}
	if input == "" {
		return gitURL{}, errGitURL
	}
	return gitURL{scheme: "file", path: input, alternative: true}, nil
}

func isHelperName(s string) bool {
	return s != "" && s[0] != '+' && s[0] != '-' && s[0] != '.' && isSchemeChars(s)
}

func isSchemeChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; !isAlpha(c) && !('0' <= c && c <= '9') && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func parseSCP(authority, path string) (gitURL, error) {
	u := gitURL{scheme: "ssh", alternative: true}
	if path == "" {
		return u, errGitURL
	}
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		user := authority[:at]
		u.user, authority = &user, authority[at+1:]
	}
	// '%' is literal host data in this spelling.
	p, err := parseSimpleURL("ssh://" + strings.ReplaceAll(authority, "%", "%25"))
	if err != nil {
		return u, errGitURL
	}
	u.host, u.port = p.host, p.port
	if len(u.host) > 1 && u.host[0] == '[' && u.host[len(u.host)-1] == ']' {
		u.host = u.host[1 : len(u.host)-1]
	}
	if strings.HasPrefix(path, "/~") {
		path = path[1:]
	}
	u.path = path
	return u, nil
}

func parseGitSchemeURL(input, scheme, rest string) (gitURL, error) {
	isHTTP := scheme == "http" || scheme == "https"
	toPath := []byte(strings.Map(func(r rune) rune {
		if strings.ContainsRune(" \t\n\f\r", r) {
			return -1
		}
		return r
	}, rest))
	for len(toPath) > 0 && (toPath[0] == '/' || toPath[0] == '\\') {
		toPath = toPath[1:]
	}
	terminators := "/"
	if isHTTP {
		terminators = "/?#"
	}
	n := strings.IndexAny(string(toPath), terminators)
	if n < 0 {
		n = len(rest)
	}
	if n > gitURLMaxLen || len(scheme) > gitURLMaxLen {
		return gitURL{}, errGitURL
	}
	u, err := parseSimpleURL(input)
	if err != nil {
		return u, err
	}
	switch u.scheme {
	case "ext":
		// git hands the whole URL to git-remote-ext as its command line.
		return gitURL{scheme: "ext", path: input, helper: true}, nil
	case "git+ssh", "ssh+git":
		u.scheme = "ssh"
	}
	switch {
	case (u.scheme == "git" || u.scheme == "ssh") && u.path == "":
		return u, errGitURL
	case u.path == "" && (u.scheme == "http" || u.scheme == "https"):
		u.path = "/"
	case (u.scheme == "git" || u.scheme == "ssh") && strings.HasPrefix(u.path, "/~"):
		u.path = u.path[1:]
	}
	if u.scheme == "ssh" {
		if h, ok := strings.CutPrefix(u.host, "["); ok {
			if inner, ok := strings.CutSuffix(h, "]:"); ok {
				u.host = inner
			} else if inner, ok := strings.CutSuffix(h, "]"); ok {
				u.host = inner
			}
		} else if strings.Count(u.host, ":") == 1 {
			u.host = strings.TrimSuffix(u.host, ":")
		}
	}
	return u, nil
}

// parseSimpleURL is gix-url's own scheme://[user[:password]@]host[:port]/path
// parser.
func parseSimpleURL(input string) (gitURL, error) {
	var u gitURL
	if strings.IndexFunc(input, isRustSpace) >= 0 || !validEscapes(input) {
		return u, errGitURL
	}
	scheme, after, ok := strings.Cut(input, ":")
	after, slashes := strings.CutPrefix(after, "//")
	if !ok || !slashes || !validScheme(scheme) {
		return u, errGitURL
	}
	u.scheme = scheme
	strict := scheme == "http" || scheme == "https"
	terminators := "/"
	if strict {
		terminators = "/?#"
	}
	authority, path := after, ""
	if i := strings.IndexAny(after, terminators); i >= 0 {
		authority, path = after[:i], after[i:]
	}
	if strings.Contains(authority, "\\") {
		return u, errGitURL
	}
	if u.path, ok = decodeUTF8(path); !ok {
		return u, errGitURL
	}
	if strings.Contains(path, "%") {
		u.encodedPath = path
	}
	hostport, hasUser, username := authority, false, ""
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		user, password, _ := strings.Cut(authority[:at], ":")
		if username, ok = decodeUTF8(user); !ok {
			return u, errGitURL
		}
		if password != "" {
			if password, ok = decodeUTF8(password); !ok {
				return u, errGitURL
			}
			u.password = &password
		}
		hostport, hasUser = authority[at+1:], true
	}
	if username != "" || u.password != nil {
		u.user = &username
	}
	unbracketed := scheme == "git" || scheme == "ssh" || scheme == "git+ssh" || scheme == "ssh+git"
	var err error
	if u.host, u.port, err = parseGitHostPort(hostport, unbracketed, strict); err != nil {
		return u, err
	}
	requiresHost := hasUser || strict || scheme == "git" || scheme == "ssh" || scheme == "ftp" || scheme == "ftps"
	if requiresHost && u.host == "" {
		return u, errGitURL
	}
	return u, nil
}

func validEscapes(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '%' {
			if i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2]) {
				return false
			}
			i += 2
		}
	}
	return true
}

func isHex(c byte) bool { return '0' <= c && c <= '9' || 'a' <= c|0x20 && c|0x20 <= 'f' }

func decodeUTF8(s string) (string, bool) {
	d := percentDecode(s)
	return d, utf8.ValidString(d)
}

func isIPv6(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.Is6() && a.Zone() == ""
}

// ipv6Literal validates a bracketed host, zone identifier included.
func ipv6Literal(host string) (string, bool) {
	address, zone, hasZone := strings.Cut(host, "%25")
	if !isIPv6(address) {
		return "", false
	}
	if !hasZone {
		return asciiLower(address), true
	}
	if _, ok := decodeUTF8(zone); !ok || zone == "" || !validEscapes(zone) ||
		strings.ContainsFunc(zone, func(r rune) bool {
			return !(r < utf8.RuneSelf && (isAlpha(byte(r)) || '0' <= r && r <= '9' || strings.ContainsRune("-._~%", r)))
		}) {
		return "", false
	}
	return asciiLower(address) + "%25" + zone, true
}

func parsePort(s string, strict bool) (string, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 && strict {
		return "", errGitURL
	}
	return strconv.FormatUint(n, 10), nil
}

func parseGitHostPort(hostport string, unbracketedIPv6, strict bool) (host, port string, err error) {
	if hostport == "" {
		return "", "", nil
	}
	if strings.HasPrefix(hostport, "[") {
		end := strings.IndexByte(hostport, ']')
		if end < 0 {
			return "", "", errGitURL
		}
		inner := hostport[1:end]
		h, valid := ipv6Literal(inner)
		if !valid {
			if strict {
				return "", "", errGitURL
			}
			h = inner
		}
		if !strict {
			var ok bool
			if h, ok = decodeUTF8(h); !ok {
				return "", "", errGitURL
			}
		}
		switch rest := hostport[end+1:]; {
		case rest == "":
			return "[" + h + "]", "", nil
		case rest == ":":
			return "[" + h + "]:", "", nil
		case rest[0] == ':':
			port, err = parsePort(rest[1:], strict)
			return "[" + h + "]", port, err
		}
		return "", "", errGitURL
	}
	if unbracketedIPv6 && (isIPv6(hostport) || strings.HasSuffix(hostport, ":") && isIPv6(hostport[:len(hostport)-1])) {
		return asciiLower(hostport), "", nil
	}
	name, digits, emptyPort := hostport, "", false
	if i := strings.LastIndexByte(hostport, ':'); i >= 0 {
		before, after := hostport[:i], hostport[i+1:]
		if before == "" || strings.Contains(before, ":") {
			if strict {
				return "", "", errGitURL
			}
			host, err = gitHostname(hostport, strict)
			return host, "", err
		}
		name, digits, emptyPort = before, after, after == ""
	}
	if host, err = gitHostname(name, strict); err != nil {
		return "", "", err
	}
	if emptyPort {
		return host + ":", "", nil
	}
	if digits != "" {
		port, err = parsePort(digits, strict)
	}
	return host, port, err
}

// gitHostname lowercases DNS-like names only. Non-HTTP hosts are decoded first,
// since git hands the decoded name to the transport.
func gitHostname(host string, strict bool) (string, error) {
	allAlnumOr := func(s, extra string) bool {
		for i := 0; i < len(s); i++ {
			if c := s[i]; !isAlpha(c) && !('0' <= c && c <= '9') && strings.IndexByte(extra, c) < 0 {
				return false
			}
		}
		return true
	}
	if strict {
		if !allAlnumOr(host, "-._~!$&'()*+,;=%") {
			return "", errGitURL
		}
	} else {
		var ok bool
		if host, ok = decodeUTF8(host); !ok {
			return "", errGitURL
		}
	}
	if allAlnumOr(host, "-._*") {
		return asciiLower(host), nil
	}
	return host, nil
}

const (
	setGitHTTPPath = " \"%<>`{}"
	setGitUserinfo = " \"#%/<>?@[\\]^`{|}"
)

func (u gitURL) String() string {
	if u.helper {
		return u.scheme + "::" + u.path
	}
	ssh := u.scheme == "ssh"
	relative := ssh && u.path != "" && u.path[0] != '/' && u.path[0] != '~'
	alternative := relative || u.alternative && u.password == nil && u.port == "" && (ssh || u.scheme == "file")
	needsBrackets := strings.Contains(u.host, ":") && !strings.HasPrefix(u.host, "[")

	var b strings.Builder
	if alternative {
		if u.user != nil {
			b.WriteString(*u.user + "@")
		}
		if needsBrackets {
			b.WriteString("[" + u.host + "]")
		} else {
			b.WriteString(u.host)
		}
		if ssh {
			b.WriteString(":")
		}
		b.WriteString(u.path)
		return b.String()
	}
	b.WriteString(u.scheme + "://")
	if u.user != nil {
		b.WriteString(percentEncode(*u.user, setGitUserinfo+":"))
		if u.password != nil {
			b.WriteString(":" + percentEncode(*u.password, setGitUserinfo))
		}
		b.WriteString("@")
	}
	switch {
	case u.host == "":
	case needsBrackets && (u.port != "" || strings.Contains(u.host, "%")):
		b.WriteString("[" + strings.ReplaceAll(u.host, "%", "%25") + "]")
	case u.scheme == "file" || u.scheme == "http" || u.scheme == "https":
		b.WriteString(u.host)
	case isIPv6(u.host):
		b.WriteString(percentEncode(u.host, setGitUserinfo))
	default:
		b.WriteString(percentEncode(u.host, setGitUserinfo+":"))
	}
	if u.port != "" {
		b.WriteString(":" + u.port)
	}
	if (ssh || u.scheme == "git") && !strings.HasPrefix(u.path, "/") {
		b.WriteString("/")
	}
	switch {
	case u.encodedPath != "" && percentDecode(u.encodedPath) == u.path:
		b.WriteString(u.encodedPath)
	case u.scheme == "http" || u.scheme == "https":
		b.WriteString(percentEncode(u.path, setGitHTTPPath))
	default:
		b.WriteString(u.path)
	}
	return b.String()
}
