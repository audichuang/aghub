package logic

// lib/git-token-forwarding.ts and hooks/use-git-forwarding.ts. Tokens are
// resolved right before a request and never kept.

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"log/slog"
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

type ResolvedOrigin struct {
	Scheme string `json:"scheme"`
	Host   string `json:"host"`
	Port   *int   `json:"port"`
}

// ForwardedToken is a token and the only origin it may be sent to.
type ForwardedToken struct {
	Token  string          `json:"token"`
	Origin *ResolvedOrigin `json:"origin"`
}

// TokenResolver finds the token of a source on this machine, nil when there is
// none.
type TokenResolver func(source string) (*ForwardedToken, error)

// ShouldForwardGitTokens holds for a capable remote only.
func ShouldForwardGitTokens(activeID string, supports bool) bool {
	return activeID != LocalConnectionID && supports
}

// EncodeGitTokens is base64 of the JSON of tokens.
func EncodeGitTokens(tokens map[string]ForwardedToken) (string, error) {
	b, err := json.Marshal(tokens, json.Deterministic(true))
	return base64.StdEncoding.EncodeToString(b), err
}

// GitTokensHeader is the value of api.ForwardTokensHeader, "" for no token.
func GitTokensHeader(tokens map[string]ForwardedToken) (string, error) {
	if len(tokens) == 0 {
		return "", nil
	}
	return EncodeGitTokens(tokens)
}

func ResolveForwardedTokens(sources []string, resolve TokenResolver) (map[string]ForwardedToken, error) {
	out := map[string]ForwardedToken{}
	for _, source := range sources {
		token, err := resolve(source)
		if err != nil {
			return nil, err
		}
		if token != nil && token.Token != "" {
			out[source] = *token
		}
	}
	return out, nil
}

// CheckForwardSources is the sources an update check fetches.
func CheckForwardSources(rows []api.SourceSummaryResponse) []string {
	remote := filter(rows, func(r api.SourceSummaryResponse) bool { return strings.ToLower(r.SourceType) != "local" })
	return union(mapped(remote, func(r api.SourceSummaryResponse) string {
		return SourceCoordinate(r.Source, r.SourceURL)
	}))
}

// GitTokens is an api.Client.GitTokens that asks resolve, right before each
// request.
func GitTokens(resolve TokenResolver) func(sources []string) (string, error) {
	return func(sources []string) (string, error) {
		tokens, err := ResolveForwardedTokens(sources, resolve)
		if err != nil {
			return "", err
		}
		return GitTokensHeader(tokens)
	}
}

// ForwardForSource is the header of a request to c about one source.
func ForwardForSource(c *api.Client, source string) (string, error) {
	if c.GitTokens == nil || source == "" {
		return "", nil
	}
	return c.GitTokens([]string{source})
}

// ForwardForCheck is the header of an update check on c. When the sources
// cannot be listed the check runs unforwarded.
func ForwardForCheck(ctx context.Context, c *api.Client, scope, root string) (string, error) {
	if c.GitTokens == nil {
		return "", nil
	}
	list, err := c.SkillSources(ctx, scope, root)
	if err != nil {
		slog.Warn("check forwarding: source list unavailable", "error", err)
		return "", nil
	}
	return c.GitTokens(CheckForwardSources(list.Sources))
}
