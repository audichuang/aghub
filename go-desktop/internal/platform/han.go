package platform

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
)

// TagChinese gives the window's untagged Chinese a language on Windows, where
// DirectWrite draws it in a Japanese font (Yu Gothic UI) when neither the app
// nor the user's settings name a language that writes Han.
func TagChinese(c *ui.Context) {
	if runtime.GOOS == "windows" {
		c.Root().Lang(hanLanguage(c.Locale(), userLanguages()))
	}
}

// hanLanguage returns "" where the system already chooses well.
func hanLanguage(shown string, user []string) string {
	for _, tag := range append([]string{shown}, user...) {
		base, _, _ := strings.Cut(strings.ToLower(tag), "-")
		switch base {
		case "zh":
			// The shown language tags its own texts.
			if tag == shown {
				return ""
			}
			return tag
		case "ja", "ko":
			return ""
		}
	}
	return "zh-Hant"
}
