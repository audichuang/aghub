// Package sanitize turns skill names into directory names, mirroring npx
// `sanitizeName`.
package sanitize

import (
	"strings"
	"unicode"
)

const maxNameLength = 255

// Name Unicode-lowercases input (as JS toLowerCase does), keeps [a-z0-9._],
// turns every other run of characters into one hyphen, trims dots and hyphens
// and truncates to 255 bytes; "unnamed-skill" if nothing is left.
func Name(input string) string {
	// İ is the only code point whose full lowercase differs from the simple one
	// in a way that survives the ASCII filter.
	return clean(strings.ReplaceAll(input, "İ", "i\u0307"), unicode.ToLower)
}

// Legacy is the ASCII-only lowercasing older aghub versions used; kept so lock
// pruning still recognizes the folders they created.
func Legacy(input string) string {
	return clean(input, func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	})
}

// PresentOnDisk reports whether the lock key has a folder among present.
func PresentOnDisk(key string, present map[string]bool) bool {
	return present[Name(key)] || present[Legacy(key)] || present[key]
}

func clean(input string, lower func(rune) rune) string {
	var b strings.Builder
	hyphen := false
	for _, r := range input {
		r = lower(r)
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' {
			b.WriteRune(r)
			hyphen = false
		} else if !hyphen {
			b.WriteByte('-')
			hyphen = true
		}
	}
	out := strings.Trim(b.String(), ".-")
	if len(out) > maxNameLength {
		out = strings.TrimRight(out[:maxNameLength], ".-")
	}
	if out == "" {
		return "unnamed-skill"
	}
	return out
}
