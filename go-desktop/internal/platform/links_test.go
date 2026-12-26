package platform

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/page/deeplink"
)

func TestABadLinkIsAnswered(t *testing.T) {
	standIn(t, "darwin")
	// The good link below is queued for a window this test does not make.
	t.Cleanup(deeplink.Clear)
	var links Links
	Prepare(logs, links.Receive)
	// The link that starts the app arrives before there is a view.
	app.(*fakeApp).openURL("aghub://import?type=skill")
	tt := ui.NewTester(func() { links.Ready(ui.Current(), i18n.Load("zh-Hant")) }, 600, 300)
	defer tt.Close()
	tt.Advance(time.Second)
	const missing, unsupported = "此技能連結缺少必要欄位。", "aghub 目前不支援此深層連結。"
	if !tt.HasExactText(missing) {
		t.Errorf("the first link shows %q", tt.Texts())
	}
	app.(*fakeApp).openURL("aghub://elsewhere")
	tt.Advance(time.Second)
	if !tt.HasExactText(missing) || !tt.HasExactText(unsupported) {
		t.Errorf("the second link shows %q", tt.Texts())
	}
	tt.Advance(10 * time.Second)
	app.(*fakeApp).openURL("aghub://import?type=skill&source=owner/repo&name=probe")
	tt.Advance(time.Second)
	if got := tt.Texts(); len(got) != 0 {
		t.Errorf("a good link, or an old answer, shows %q", got)
	}
}
