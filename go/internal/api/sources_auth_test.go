package api

import "testing"

func TestForwardedTokenStaysOnItsOrigin(t *testing.T) {
	const source = "https://github.com/o/r.git"
	at := func(scheme, host string, port *uint16) map[string]forwardedToken {
		return map[string]forwardedToken{source: {"t", &tokenOrigin{scheme, host, port}}}
	}
	port := func(p uint16) *uint16 { return &p }
	for _, c := range []struct {
		name               string
		tokens             map[string]forwardedToken
		source             string
		compatible, strict bool
	}{
		{"same origin", at("https", "github.com", port(443)), source, true, true},
		{"other host", at("https", "evil.invalid", port(443)), source, false, false},
		{"other port", at("https", "github.com", port(8443)), source, false, false},
		{"downgrade", at("http", "github.com", port(80)), source, false, false},
		{"no port is not the default one", at("https", "github.com", nil), source, false, false},
		{"unpinned", map[string]forwardedToken{source: {Token: "t"}}, source, true, true},
		{"other source", at("https", "github.com", port(443)), "https://github.com/o/other.git", false, false},
		{"same path, other host", at("https", "github.com", port(443)), "https://evil.invalid/o/r.git", false, false},
	} {
		for _, mode := range []struct{ strict, want bool }{{false, c.compatible}, {true, c.strict}} {
			if token, ok := forwardedFor(c.tokens, c.source, mode.strict); ok != mode.want || ok != (token == "t") {
				t.Errorf("%s, strict=%t: %q %t, want %t", c.name, mode.strict, token, ok, mode.want)
			}
		}
	}
}
