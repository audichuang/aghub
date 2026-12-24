package git

import (
	"runtime"
	"slices"
	"strings"
)

// RemoteSourceType is the lock file's sourceType.
type RemoteSourceType string

const (
	SourceGithub RemoteSourceType = "github"
	SourceGitlab RemoteSourceType = "gitlab"
	SourceGit    RemoteSourceType = "git"
)

// ResolvedRemoteSource is a normalized remote source.
type ResolvedRemoteSource struct {
	Source     string
	SourceType RemoteSourceType
	SourceURL  string
	CloneURL   string
	Host       string // lowercase; "" when none can be derived
}

// LockSource is the identifier a lock entry records.
func (r ResolvedRemoteSource) LockSource() string {
	if strings.HasPrefix(r.SourceURL, "git@") {
		return r.SourceURL
	}
	return r.Source
}

// SourceError reports an input that is not a usable source.
type SourceError struct{ Source string }

func (e *SourceError) Error() string {
	return "Invalid GitHub shorthand '" + e.Source + "'"
}

func invalidShorthand(source string) error {
	return &SourceError{Source: RedactSourceCredentials(source)}
}

// IsGithubComHost reports whether host is the public GitHub origin.
func IsGithubComHost(host string) bool {
	return asciiLower(strings.TrimRight(strings.TrimSpace(host), ".")) == "github.com"
}

// GithubAPIHost maps exactly github.com to api.github.com, else "".
func GithubAPIHost(host string) string {
	if IsGithubComHost(host) {
		return "api.github.com"
	}
	return ""
}

// pathComponents mirrors the Normal components of Rust's std::path::Path, which
// differ per platform. hasRoot and allNormal mirror has_root() and "every
// component is Normal".
func pathComponents(path string) (parts []string, hasRoot, allNormal bool) {
	allNormal = true
	separator := func(r rune) bool { return r == '/' }
	if runtime.GOOS == "windows" {
		separator = func(r rune) bool { return r == '/' || r == '\\' }
		if len(path) >= 2 && isAlpha(path[0]) && path[1] == ':' {
			path, allNormal = path[2:], false
		}
	}
	hasRoot = path != "" && separator(rune(path[0]))
	if hasRoot || path == "." || (len(path) > 1 && path[0] == '.' && separator(rune(path[1]))) {
		allNormal = false
	}
	for _, p := range strings.FieldsFunc(path, separator) {
		switch p {
		case ".":
		case "..":
			allNormal = false
		default:
			parts = append(parts, p)
		}
	}
	return parts, hasRoot, allNormal
}

// trimGitSuffix strips every trailing ".git", like str::trim_end_matches.
func trimGitSuffix(s string) string {
	for strings.HasSuffix(s, ".git") {
		s = strings.TrimSuffix(s, ".git")
	}
	return s
}

func normalizeRepoPath(path string) (string, bool) {
	segments, _, _ := pathComponents(path)
	if len(segments) < 2 {
		return "", false
	}
	last := len(segments) - 1
	if segments[last] = trimGitSuffix(segments[last]); segments[last] == "" {
		return "", false
	}
	return strings.Join(segments, "/"), true
}

func parseGithubRepoShorthand(source string) (owner, repo string, err error) {
	trimmed := strings.TrimSpace(source)
	var segments []string
	if u, perr := parseWebURL(trimmed); perr == nil {
		if u.scheme != "github" {
			return "", "", invalidShorthand(source)
		}
		path := strings.Trim(u.path, "/")
		if u.host != "" {
			if path == "" {
				path = u.host
			} else {
				path = u.host + "/" + path
			}
		}
		segments, _, _ = pathComponents(path)
	} else {
		parts, hasRoot, allNormal := pathComponents(trimmed)
		if hasRoot || !allNormal {
			return "", "", invalidShorthand(source)
		}
		segments = parts
	}
	if len(segments) != 2 {
		return "", "", invalidShorthand(source)
	}
	if segments[1] = trimGitSuffix(segments[1]); segments[1] == "" {
		return "", "", invalidShorthand(source)
	}
	return segments[0], segments[1], nil
}

func githubSource(owner, repo string) ResolvedRemoteSource {
	url := "https://github.com/" + percentEncode(owner, setPathSegment) +
		"/" + percentEncode(repo+".git", setPathSegment)
	return ResolvedRemoteSource{
		Source:     owner + "/" + repo,
		SourceType: SourceGithub,
		SourceURL:  url,
		CloneURL:   url,
		Host:       "github.com",
	}
}

func sourceTypeFromHost(host string) RemoteSourceType {
	switch host {
	case "github.com":
		return SourceGithub
	case "gitlab.com":
		return SourceGitlab
	}
	return SourceGit
}

func stripSCPLikePassword(source string) (string, bool) {
	if strings.Contains(source, "://") {
		return "", false
	}
	// No ':' before the first '@' means no password.
	firstAt := strings.IndexByte(source, '@')
	if firstAt < 0 || !strings.Contains(source[:firstAt], ":") {
		return "", false
	}
	// The userinfo ends at the LAST '@' that still has host:path after it.
	for at := len(source) - 1; at >= 0; at-- {
		if source[at] != '@' || !strings.Contains(source[at+1:], ":") {
			continue
		}
		user, password, ok := strings.Cut(source[:at], ":")
		if !ok || user == "" || password == "" {
			return "", false
		}
		return user + "@" + source[at+1:], true
	}
	return "", false
}

// NormalizeRepoSourceFromURL returns the "owner/repo" style path of a URL.
func NormalizeRepoSourceFromURL(sourceURL string) (string, bool) {
	trimmed := strings.TrimSpace(sourceURL)
	if u, err := parseWebURL(trimmed); err == nil {
		return normalizeRepoPath(u.path)
	}
	u, err := parseGitURL(trimmed)
	if err != nil || u.scheme == "file" {
		return "", false
	}
	return normalizeRepoPath(strings.ToValidUTF8(u.path, "\uFFFD"))
}

// NormalizeTFSCloneURL strips a trailing .git from Azure DevOps Server / TFS
// (/_git/) URLs, which TFS rejects. Other URLs come back unchanged.
func NormalizeTFSCloneURL(url string) string {
	if !strings.Contains(url, "/_git/") {
		return url
	}
	if stripped, ok := strings.CutSuffix(strings.TrimRight(url, "/"), ".git"); ok {
		return stripped
	}
	return url
}

// ResolveRemoteSource parses a user or lock supplied source. Errors are
// *SourceError.
func ResolveRemoteSource(source string) (ResolvedRemoteSource, error) {
	parseInput := strings.TrimSpace(source)
	if stripped, ok := stripSCPLikePassword(parseInput); ok {
		parseInput = stripped
	}

	if u, err := parseWebURL(parseInput); err == nil {
		switch u.scheme {
		case "http", "https":
			// Credentials are never persisted.
			u.username, u.password = "", ""
			clean := u.String()
			name, ok := NormalizeRepoSourceFromURL(clean)
			if !ok {
				name = clean
			}
			return ResolvedRemoteSource{
				Source:     name,
				SourceType: sourceTypeFromHost(u.host),
				SourceURL:  clean,
				CloneURL:   clean,
				Host:       strings.ToLower(u.host),
			}, nil
		case "github":
			owner, repo, err := parseGithubRepoShorthand(parseInput)
			if err != nil {
				return ResolvedRemoteSource{}, err
			}
			return githubSource(owner, repo), nil
		}
	}

	if u, err := parseGitURL(parseInput); err == nil && u.scheme != "file" {
		ssh := u.scheme == "ssh"
		hadSecret := u.password != nil || (!ssh && u.user != nil)
		u.password = nil
		if !ssh {
			u.user = nil
		}
		sourceURL := u.String()
		// The fallback must not hand the password back; a clean input stays
		// as typed.
		name, ok := NormalizeRepoSourceFromURL(parseInput)
		if !ok {
			name = parseInput
			if hadSecret {
				name = sourceURL
			}
		}
		return ResolvedRemoteSource{
			Source:     name,
			SourceType: sourceTypeFromHost(u.host),
			SourceURL:  sourceURL,
			CloneURL:   sourceURL,
			Host:       strings.ToLower(u.host),
		}, nil
	}

	owner, repo, err := parseGithubRepoShorthand(parseInput)
	if err != nil {
		return ResolvedRemoteSource{}, err
	}
	return githubSource(owner, repo), nil
}

// SourceHasCredentials reports whether source carries a secret in its userinfo.
// It starts from the redactor's (over-eager) answer and only lets off shapes
// proven to hold no secret.
func SourceHasCredentials(source string) bool {
	s := strings.TrimSpace(source)
	return RedactSourceCredentials(s) != s && !provablySecretFree(s)
}

func provablySecretFree(s string) bool {
	// Windows drive path (C:\Users\a@b\skills): no later ':' and the path goes
	// on with '\' after the last '@'.
	if len(s) >= 3 && s[1] == ':' && s[2] == '\\' {
		at := strings.LastIndexByte(s, '@')
		return isAlpha(s[0]) && !strings.Contains(s[3:], ":") &&
			at >= 0 && strings.Contains(s[at+1:], "\\")
	}
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok {
		return false
	}
	// A remote-helper address (codecommit::https://…) is not parsed here, and
	// the URL parser reads '\' as '/', hiding https://DOMAIN\user:PW@host.
	plain := scheme != "" && !slices.ContainsFunc([]rune(scheme), func(c rune) bool {
		return !(c < 128 && (isAlpha(byte(c)) || ('0' <= c && c <= '9') || strings.ContainsRune("+-.", c)))
	})
	if !plain || strings.Contains(rest, "\\") {
		return false
	}
	if strings.EqualFold(scheme, "ssh") {
		// Everything before the last '@' must be a bare user.
		at := strings.LastIndexByte(rest, '@')
		return at >= 0 && !strings.ContainsAny(rest[:at], ":/?#")
	}
	// Only a single '@' in the last path segment (a ref) is let off; an empty
	// port (u:/PW@host) is a password.
	authority := rest
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority = rest[:i]
	}
	if strings.HasSuffix(authority, ":") || strings.Count(rest, "@") != 1 ||
		strings.Contains(rest[strings.LastIndexByte(rest, '@')+1:], "/") {
		return false
	}
	u, err := parseWebURL(s)
	return err == nil && u.username == "" && u.password == ""
}

// passwordFragment is the raw text between the userinfo's ':' and the first '@'.
func passwordFragment(source string) string {
	body := strings.TrimSpace(source)
	if _, rest, ok := strings.Cut(body, "://"); ok {
		body = rest
	}
	userinfo, _, ok := strings.Cut(body, "@")
	if !ok {
		return ""
	}
	_, password, _ := strings.Cut(userinfo, ":")
	return password
}

// StripSourceCredentials returns a recorded source safe to hand out and still
// usable as one.
func StripSourceCredentials(source string) string {
	if !SourceHasCredentials(source) {
		return source
	}
	// Resolution can hand the secret back (':TOK@host:o/r' falls through to
	// GitHub shorthand), so accept the result only when it is provably clean.
	secret := passwordFragment(source)
	if r, err := ResolveRemoteSource(source); err == nil &&
		!SourceHasCredentials(r.SourceURL) &&
		(secret == "" || !strings.Contains(r.SourceURL, secret)) {
		return r.SourceURL
	}
	return RedactSourceCredentials(source)
}
