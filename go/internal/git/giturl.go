package git

import (
	"errors"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The part of gix-url that source resolution observes (scp-like and the URL
// shapes the WHATWG parser rejects or leaves to git).
type gitURL struct {
	scheme, host, port, path string
	user, password           *string
	alternative              bool // scp spelling, serialized back as such
}

var errGitURL = errors.New("invalid git url")

func parseGitURL(input string) (gitURL, error) {
	if scheme, rest, ok := strings.Cut(input, "://"); ok {
		return parseGitSchemeURL(asciiLower(scheme), rest)
	}
	if colon := strings.IndexByte(input, ':'); colon >= 0 &&
		!strings.Contains(input[:colon], "/") &&
		!(runtime.GOOS == "windows" && colon == 1) {
		return parseSCP(input[:colon], input[colon+1:])
	}
	return gitURL{scheme: "file", path: input}, nil
}

func parseSCP(authority, path string) (gitURL, error) {
	u := gitURL{scheme: "ssh", alternative: true}
	if path == "" {
		return u, errGitURL
	}
	if err := u.setAuthority(authority); err != nil || u.host == "" {
		return u, errGitURL
	}
	if strings.HasPrefix(path, "/~") {
		path = path[1:]
	}
	u.path = path
	return u, nil
}

func parseGitSchemeURL(scheme, rest string) (gitURL, error) {
	u := gitURL{scheme: scheme}
	if scheme == "file" {
		u.path = rest
		return u, nil
	}
	if !validScheme(scheme) {
		return u, errGitURL
	}
	if scheme == "git+ssh" || scheme == "ssh+git" {
		u.scheme = "ssh"
	}
	authority, path := rest, ""
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		authority, path = rest[:i], rest[i:]
	}
	// The URL form is stricter than scp (the oracle rejects these as sources).
	if strings.IndexFunc(authority, isRustSpace) >= 0 {
		return u, errGitURL
	}
	if err := u.setAuthority(authority); err != nil || u.host == "" || strings.Contains(u.host, "%") {
		return u, errGitURL
	}
	if path == "" {
		if u.scheme == "ssh" || u.scheme == "git" {
			return u, errGitURL
		}
		path = "/"
	}
	u.path = path
	return u, nil
}

// setAuthority parses [user[:password]@]host[:port].
func (u *gitURL) setAuthority(authority string) error {
	hostport := authority
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		user, password, hasPassword := strings.Cut(authority[:at], ":")
		user = percentDecode(user)
		u.user = &user
		if hasPassword {
			password = percentDecode(password)
			u.password = &password
		}
		hostport = authority[at+1:]
	}
	host, port := hostport, ""
	if strings.HasPrefix(hostport, "[") {
		end := strings.IndexByte(hostport, ']')
		if end < 0 {
			return errGitURL
		}
		host, port = hostport[1:end], strings.TrimPrefix(hostport[end+1:], ":")
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	} else if i := strings.LastIndexByte(hostport, ':'); i >= 0 {
		host, port = hostport[:i], hostport[i+1:]
	}
	if port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return errGitURL
		}
	}
	if strings.IndexFunc(host, func(r rune) bool { return r == '\\' || isRustSpace(r) }) >= 0 ||
		(host == "" && u.user != nil) {
		return errGitURL
	}
	// Observed in the oracle: only an all-ASCII host is lowercased.
	if isASCII(host) {
		host = asciiLower(host)
	}
	u.host, u.port = host, port
	return nil
}

func isASCII(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= utf8.RuneSelf }) < 0
}

func (u gitURL) String() string {
	var b strings.Builder
	alternative := u.alternative && (u.scheme == "ssh" || u.scheme == "file")
	if !alternative {
		b.WriteString(u.scheme + "://")
	}
	if u.user != nil {
		if alternative {
			b.WriteString(*u.user)
		} else {
			b.WriteString(percentEncode(*u.user, setUserinfo))
			if u.password != nil {
				b.WriteString(":" + percentEncode(*u.password, setUserinfo))
			}
		}
		b.WriteString("@")
	}
	b.WriteString(u.host)
	if u.port != "" {
		b.WriteString(":" + u.port)
	}
	if alternative {
		if u.scheme == "ssh" {
			b.WriteString(":")
		}
	} else if (u.scheme == "ssh" || u.scheme == "git") && !strings.HasPrefix(u.path, "/") {
		b.WriteString("/")
	}
	b.WriteString(u.path)
	return b.String()
}
