package skillssh

import (
	"bytes"
	"os"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
)

func TestFeaturedMatchesTheApp(t *testing.T) {
	want, err := os.ReadFile("../../../../crates/desktop/src/data/featured-skills.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(featuredJSON, want) || len(featured) == 0 {
		t.Error("featured-skills.json differs from the React app's; copy it again")
	}
}

// The wanted strings are Intl.NumberFormat's short compact notation in node.
func TestCompactNumber(t *testing.T) {
	for lang, cases := range map[string]map[int64]string{
		"en": {999: "999", 1000: "1K", 1049: "1K", 1050: "1.1K", 1234: "1.2K", 9999: "10K", 12345: "12K", 99999: "100K",
			999499: "999K", 999999: "1M", 1234567: "1.2M", 99999999: "100M", 1234567890: "1.2B", 1000000000000: "1T"},
		"zh-Hant": {1234: "1234", 9999: "9999", 10000: "1萬", 10499: "1萬", 12345: "1.2萬", 99999: "10萬", 123456: "12萬",
			999999: "100萬", 9999999: "1000萬", 12345678: "1235萬", 99999999: "1億", 1234567890: "12億", 1000000000000: "1兆"},
		"zh-Hans": {12345: "1.2万", 123456789: "1.2亿", 1000000000000: "1万亿"},
	} {
		compact := compactNumber(i18n.Load(lang))
		for n, want := range cases {
			if got := compact(n); got != want {
				t.Errorf("%s %d = %q, want %q", lang, n, got, want)
			}
		}
	}
}
