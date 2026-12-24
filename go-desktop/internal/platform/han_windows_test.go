package platform

import (
	"bytes"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestChineseInAnEnglishWindowIsNotJapanese(t *testing.T) {
	draw := func(prepare func(*ui.Context), lang string) []byte {
		tt := ui.NewTester(func() {
			if prepare != nil {
				prepare(ui.Current())
			}
			ui.Text("直骨，。").Style(s.FontSize(48)).Lang(lang)
		}, 300, 100)
		defer tt.Close()
		tt.SetLocale("en-US")
		tt.Frame()
		return bytes.Clone(tt.Image().Pix)
	}
	want := hanLanguage("en-US", userLanguages())
	if want == "" {
		t.Skip("this user reads Chinese, Japanese or Korean: the system chooses")
	}
	if !bytes.Equal(draw(TagChinese, ""), draw(nil, want)) {
		t.Errorf("untagged Chinese is not drawn as %s", want)
	}
}
