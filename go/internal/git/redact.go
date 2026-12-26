package git

import (
	"strings"
	"unicode"
)

// RedactURLUserinfo replaces the userinfo of every scheme://user:secret@host in
// free-form text with ***.
func RedactURLUserinfo(s string) string { return redactUserinfo(s, true) }

// stopAtWhitespace is for free-form text. A SOURCE is one token, so there a
// password may itself hold a space or tab.
func redactUserinfo(s string, stopAtWhitespace bool) string {
	var out strings.Builder
	rest := s
	for {
		rel := strings.Index(rest, "://")
		if rel < 0 {
			break
		}
		out.WriteString(rest[:rel+3])
		rest = rest[rel+3:]

		token := rest
		if stopAtWhitespace {
			if i := strings.IndexFunc(rest, isRustSpace); i >= 0 {
				token = rest[:i]
			}
		}
		authority := token
		if i := strings.IndexAny(token, "/?#"); i >= 0 {
			authority = token[:i]
		}

		at := strings.LastIndexByte(authority, '@')
		if at < 0 {
			if last := strings.LastIndexByte(token, '@'); last >= 0 {
				prefix := token[:last]
				if i := strings.IndexAny(prefix, "/?#"); i >= 0 {
					prefix = prefix[:i]
				}
				if strings.Contains(prefix, ":") {
					at = last
				}
			}
		}
		if at >= 0 {
			out.WriteString("***@")
			rest = rest[at+1:]
		}
	}
	out.WriteString(rest)
	return out.String()
}

func isRustSpace(r rune) bool { return unicode.Is(unicode.White_Space, r) }

// RedactSourceCredentials makes a SOURCE (clone URL or scheme-less scp-like
// remote) safe to log or put in a message.
func RedactSourceCredentials(source string) string {
	return redactSchemelessUserinfo(redactUserinfo(source, false))
}

// Takes the LAST '@' because a password may itself contain '/' or '@';
// over-redacting a pathological path is preferred to leaking.
func redactSchemelessUserinfo(source string) string {
	if strings.Contains(source, "://") {
		return source
	}
	first, _, _ := strings.Cut(source, "/")
	if !strings.Contains(first, ":") {
		return source
	}
	at := strings.LastIndexByte(source, '@')
	if at < 0 || !strings.Contains(source[:at], ":") {
		return source
	}
	return "***" + source[at:]
}
