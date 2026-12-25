// Package update is the read half of crates/skill-update: which installed
// skills differ from their source, and what a source offers.
package update

import (
	"strings"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/jsonc"
)

// SourceRef is one upstream coordinate; entries sharing it are fetched once.
type SourceRef struct {
	Source string
	Ref    string
	HasRef bool // false: the default branch
}

func sourceRef(source string, ref *string) SourceRef {
	if ref == nil {
		return SourceRef{Source: source}
	}
	return SourceRef{source, *ref, true}
}

func (s SourceRef) refPtr() *string {
	if !s.HasRef {
		return nil
	}
	return &s.Ref
}

// debugRef spells an optional ref as Rust's Debug does, for -v lines.
func debugRef(ref *string) string {
	if ref == nil {
		return "None"
	}
	return "Some(" + jsonc.Quote(*ref) + ")"
}

// Why a source cannot be checked, in the wire spelling.
const (
	ReasonAuth              = "auth"
	ReasonNetwork           = "network"
	ReasonDiskFull          = "diskFull"
	ReasonLocal             = "local"
	ReasonSSH               = "ssh"
	ReasonUnsupportedScheme = "unsupportedScheme"
	ReasonNoPath            = "noPath"
	ReasonNotUpstream       = "notUpstream"
	ReasonTimeout           = "timeout"
	ReasonAmbiguousHost     = "ambiguousHost"
)

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// precheck answers why a source can never be fetched, "" if it may.
func precheck(sourceType, source string) string {
	if asciiLower(sourceType) == "local" {
		return ReasonLocal
	}
	s := strings.TrimSpace(source)
	if strings.HasPrefix(s, "git@") {
		return ReasonSSH
	}
	if scheme, _, ok := strings.Cut(s, "://"); ok {
		switch asciiLower(scheme) {
		case "https":
			return ""
		case "ssh":
			return ReasonSSH
		case "file":
			return ReasonLocal
		}
		return ReasonUnsupportedScheme
	}
	return ""
}

func carriesAuthority(source string) bool {
	return strings.Contains(source, "://") || strings.ContainsAny(source, "@:")
}

func reconstructSourceURL(source, sourceType string) string {
	source = strings.TrimSpace(source)
	kind := asciiLower(sourceType)
	if kind == "local" {
		return source
	}
	if carriesAuthority(source) {
		if resolved, err := git.ResolveRemoteSource(source); err == nil {
			return resolved.CloneURL
		}
		return source
	}
	host := map[string]string{"github": "github.com", "gitlab": "gitlab.com"}[kind]
	if host == "" {
		return source
	}
	path := strings.Trim(source, "/")
	if len(path) >= len(host) && asciiLower(path[:len(host)]) == host {
		rest := strings.TrimPrefix(path[len(host):], ".")
		if rest == "" || rest[0] == '/' {
			path = strings.TrimLeft(rest, "/")
		}
	}
	for strings.HasSuffix(path, ".git") {
		path = strings.TrimSuffix(path, ".git")
	}
	if path = strings.Trim(path, "/"); path == "" {
		return source
	}
	candidate := "https://" + host + "/" + path + ".git"
	if resolved, err := git.ResolveRemoteSource(candidate); err == nil {
		return resolved.CloneURL
	}
	return source
}

// entryCloneSource is the recorded URL, else one rebuilt from the source.
func entryCloneSource(source string, sourceURL *string, sourceType string) string {
	if sourceURL != nil {
		if recorded := strings.TrimSpace(*sourceURL); recorded != "" {
			return recorded
		}
	}
	return reconstructSourceURL(source, sourceType)
}

// knownCloneSource is entryCloneSource, refusing to guess a host.
func knownCloneSource(source string, sourceURL *string, sourceType string) (string, bool) {
	if sourceURL != nil {
		if recorded := strings.TrimSpace(*sourceURL); recorded != "" {
			return recorded, true
		}
	}
	trimmed := strings.TrimSpace(source)
	kind := asciiLower(sourceType)
	if kind == "github" || kind == "local" || strings.Contains(trimmed, "://") || strings.Contains(trimmed, ":") {
		return reconstructSourceURL(source, sourceType), true
	}
	return "", false
}

func hostIsGuessed(source string, sourceURL *string, sourceType string) bool {
	_, known := knownCloneSource(source, sourceURL, sourceType)
	return asciiLower(sourceType) == "gitlab" && !known
}

// remoteOwner is "host/path" of a remote URL, without credentials.
func remoteOwner(sourceURL string) (string, bool) {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" || strings.HasPrefix(sourceURL, "file:") {
		return "", false
	}
	var authority, path, defaultPort string
	if scheme, rest, ok := strings.Cut(sourceURL, "://"); ok {
		defaultPort = map[string]string{"http": ":80", "https": ":443", "ssh": ":22", "git": ":9418"}[asciiLower(scheme)]
		if defaultPort == "" {
			return "", false
		}
		authority, path, _ = strings.Cut(rest, "/")
	} else {
		hostAndPath := sourceURL[strings.LastIndex(sourceURL, "@")+1:]
		if authority, path, ok = strings.Cut(hostAndPath, ":"); !ok {
			return "", false
		}
	}
	authority = asciiLower(authority[strings.LastIndex(authority, "@")+1:])
	if defaultPort != "" {
		authority = strings.TrimSuffix(authority, defaultPort)
	}
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	path = strings.TrimRight(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	if authority == "" || path == "" {
		return "", false
	}
	return authority + "/" + path, true
}

func resolvableOrigin(source string, sourceURL *string, sourceType string) (string, bool) {
	var candidates []string
	if sourceURL != nil {
		candidates = []string{*sourceURL, reconstructSourceURL(*sourceURL, sourceType)}
	}
	for _, candidate := range append(candidates, reconstructSourceURL(source, sourceType)) {
		if origin, ok := remoteOwner(candidate); ok {
			return origin, true
		}
	}
	return "", false
}

// sourceOrigin is the repository identity a lock entry belongs to.
func sourceOrigin(source string, sourceURL *string, sourceType string) string {
	if origin, ok := resolvableOrigin(source, sourceURL, sourceType); ok {
		return origin
	}
	return "unresolved:" + asciiLower(strings.TrimSpace(sourceType)) + ":" + strings.TrimSpace(source)
}

// sourceMatches reports whether what the user typed names the entry's source.
func sourceMatches(want, source string, sourceURL *string, sourceType string) bool {
	if sourceURL != nil && *sourceURL == want {
		return true
	}
	if trimmed := strings.TrimSpace(want); carriesAuthority(trimmed) {
		if origin, ok := resolvableOrigin(trimmed, nil, "git"); ok {
			return origin == sourceOrigin(source, sourceURL, sourceType)
		}
	}
	return source == want
}

// CredentialHost is the host a token for source would be sent to, "" if the
// clone URL has none.
func CredentialHost(source string) string {
	resolved, err := git.ResolveRemoteSource(source)
	if err != nil {
		return ""
	}
	for _, prefix := range []string{"https://", "http://", "git@"} {
		if rest, ok := strings.CutPrefix(resolved.CloneURL, prefix); ok {
			if i := strings.IndexAny(rest, "/:"); i >= 0 {
				rest = rest[:i]
			}
			return rest
		}
	}
	return ""
}
