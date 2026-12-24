package platform

import "testing"

func TestHanLanguage(t *testing.T) {
	for _, c := range []struct {
		shown string
		user  []string
		want  string
	}{
		{"en", []string{"en-US"}, "zh-Hant"},
		{"en", []string{"en-US", "zh-CN"}, "zh-CN"},
		{"en", []string{"en-US", "ja", "zh-TW"}, ""},
		{"zh-Hant", []string{"en-US"}, ""},
	} {
		if got := hanLanguage(c.shown, c.user); got != c.want {
			t.Errorf("hanLanguage(%q, %q) = %q, want %q", c.shown, c.user, got, c.want)
		}
	}
}
