package app

import (
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// The credential hint is said while a check runs, and not after one.
func TestCredentialSpeedHint(t *testing.T) {
	quick := openActions(t, nil)
	if quick.HasText(zh.T("credentialSpeedHint")) {
		t.Error("said after the check had ended")
	}

	a := openActions(t, nil)
	a.net.Set(stub.SubagentsRule{Method: "GET", Path: "skills/check-updates", Hold: true})
	if err := a.Click(zh.T("refreshSkills")); err != nil {
		t.Fatal(err)
	}
	a.until("hint", func() bool { return a.HasText(zh.T("credentialSpeedHint")) })
	a.net.Release()
}
