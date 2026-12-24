package page

import (
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
)

func TestSetLanguageReachesEveryCopy(t *testing.T) {
	table := i18n.Load("zh-Hant")
	held := table
	for _, tag := range []string{"en", "zh-Hans", "zh-Hant"} {
		SetLanguage(table, tag)
		for _, key := range []string{"settings", "languageDescription", "menu.close"} {
			if want, got := i18n.Load(tag).T(key), held.T(key); got != want {
				t.Errorf("%s %s: %q, want %q", tag, key, got, want)
			}
		}
	}
}
