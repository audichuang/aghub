package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// The credential hint is said while a check runs, and not after one.
func TestCredentialSpeedHint(t *testing.T) {
	quick := openActions(t, nil)
	if quick.HasText(zh.T("credentialSpeedHint")) {
		t.Error("said after the check had ended")
	}

	// Only a machine with no credential is told to add one.
	none := answer("GET", "/credentials", `[]`)
	a := openActions(t, nil, none)
	a.net.Set(none, stub.SubagentsRule{Method: "GET", Path: "skills/check-updates", Hold: true})
	if err := a.Click(zh.T("refreshSkills")); err != nil {
		t.Fatal(err)
	}
	a.until("hint", func() bool { return a.HasText(zh.T("credentialSpeedHint")) })
	a.net.Release()
}

// The time in the refresh tooltip is in the app's language whatever the
// system's is, for every table shipped.
func TestLastCheckedInTheAppsLanguage(t *testing.T) {
	for lang, want := range map[string]string{
		"en": "Last checked 3 hours ago", "zh-Hant": "上次檢查 3 小時前", "zh-Hans": "上次检查 3小时前",
	} {
		m := &Model{t: i18n.Load(lang), checkedAt: time.Now().Add(-3 * time.Hour)}
		if got := m.lastChecked(); got != want {
			t.Errorf("%s: %q, want %q", lang, got, want)
		}
	}

	a := openActions(t, nil)
	a.SetLocale("en-US")
	if err := a.Click(zh.T("refreshSkills")); err != nil {
		t.Fatal(err)
	}
	a.until("toast", func() bool { return a.HasText(zh.T("skillCheckCompleteWithUpdates", "count", 1)) })
	// The press hid the tip until the pointer comes back.
	button, _ := a.AccessByRole(ui.RoleButton, zh.T("refreshSkills"))
	a.MoveTo(ui.Point{})
	a.Advance(time.Second)
	a.MoveTo(button.Bounds.Center())
	a.Advance(time.Second)
	if want := zh.T("lastCheckedAgo", "time", "現在"); !a.HasText(want) {
		t.Errorf("no %q in %q", want, a.Texts())
	}
}
