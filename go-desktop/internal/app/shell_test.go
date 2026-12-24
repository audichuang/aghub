package app

import (
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/connections"
	"github.com/audichuang/aghub/go-desktop/internal/page/deeplink"
	"github.com/audichuang/aghub/go-desktop/internal/page/onboarding"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// Each test model has fresh preferences, so every one would open the welcome
// over what it tests. The tests of the welcome turn it back on.
func init() { onboarding.FirstRunWelcome = false }

func wait(tt *ui.Tester) {
	for range 25 {
		tt.Advance(80 * time.Millisecond)
		time.Sleep(4 * time.Millisecond)
	}
}

func port(t *testing.T, address string) int {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func press(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("%v; shown: %q", err, tt.Texts())
	}
	wait(tt)
}

// The frame's tour points at the real sidebar.
func TestFirstRunWelcomeAndTour(t *testing.T) {
	onboarding.FirstRunWelcome = true
	defer func() { onboarding.FirstRunWelcome = false }()
	_, tt := open(t, stub.New(stub.Options{}))
	wait(tt)
	for _, label := range []string{"下一步", "下一步", "開始使用"} {
		press(t, tt, label)
	}
	for _, step := range []string{"第 1 步，共 4 步", "第 2 步，共 4 步", "第 3 步，共 4 步", "第 4 步，共 4 步"} {
		if !tt.HasText(step) {
			t.Fatalf("no %s: %q", step, tt.Texts())
		}
		if step != "第 4 步，共 4 步" {
			press(t, tt, "下一步")
		}
	}
	press(t, tt, "繼續")
	// Without a project the tour goes on to the button adding one.
	if !tt.HasText("新增你的第一個專案") {
		t.Errorf("no setup guide: %q", tt.Texts())
	}
}

func TestSwitchingHostsFromTheSidebar(t *testing.T) {
	remote := httptest.NewServer(stub.New(stub.Options{Empty: true}))
	defer remote.Close()
	hold := make(chan struct{})
	fake := &connections.Fake{Port: port(t, remote.URL), Hold: map[string]chan struct{}{"connect_remote": hold}}
	was := connections.DefaultBackend
	connections.DefaultBackend = fake
	defer func() { connections.DefaultBackend = was }()

	server := httptest.NewServer(stub.New(stub.Options{}))
	defer server.Close()
	m := newModel(t, server.URL+"/api/v1")
	if _, err := m.env.Store.AddConnection(logic.Connection{Label: "開發虛擬機", SSHTarget: "devbox"}); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(m.View, 1200, 800)
	defer tt.Close()
	if err := m.Settle(tt, nil); err != nil {
		t.Fatal(err)
	}
	local := m.api
	if !tt.HasText("skill-creator") {
		t.Fatalf("no skills of this machine: %q", tt.Texts())
	}

	press(t, tt, "連線")
	press(t, tt, "開發虛擬機")
	if !tt.HasText("正在連線到 開發虛擬機") || tt.HasText("skill-creator") {
		t.Fatalf("not waiting: %q", tt.Texts())
	}
	close(hold)
	wait(tt)
	if m.api == local || tt.HasText("skill-creator") {
		t.Fatalf("still on this machine's skills: %q", tt.Texts())
	}

	press(t, tt, "連線")
	press(t, tt, "本機")
	if m.api != local || !tt.HasText("skill-creator") {
		t.Errorf("not back: %q", tt.Texts())
	}
}

func TestDeepLinkOpensOverThePage(t *testing.T) {
	_, tt := open(t, stub.New(stub.Options{}))
	intent, key := logic.ParseDeepLink("aghub://import?type=skill&source=anthropics/skills&name=pdf")
	if intent == nil {
		t.Fatal(key)
	}
	deeplink.Deliver(*intent)
	wait(tt)
	if !tt.HasText("確認匯入") {
		t.Fatalf("no dialog: %q", tt.Texts())
	}
	press(t, tt, "取消")
}
