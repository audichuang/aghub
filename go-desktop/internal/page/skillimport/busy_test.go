package skillimport_test

import (
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// Neither the X, Escape nor cancel drops a request that is writing, and the
// answer still closes the dialog.
func TestBusyDialogsStay(t *testing.T) {
	var shown *ui.Signal[bool]
	for name, c := range map[string]struct {
		view         func(*page.Env)
		method, path string
		answer       string
		start        func(pagetest.Page)
	}{
		"sync": {syncDialog(&shown), "POST", "skills/git/sync", `{"success":true,"error":null}`, func(p pagetest.Page) {
			click(t, p, "掃描")
			wait(t, p, "the match", func() bool { return p.HasText("anthropic") })
			click(t, p, "確認")
		}},
		"bind": {func(e *page.Env) {
			shown = ui.NewSignal(true)
			skillimport.CredentialBindingDialog(e, shown, skillimport.BindingOptions{BindingSource: repoURL})
		}, "PUT", "credentials/source-bindings", `{"source":"https://github.com/acme/agent-skills","credentialId":"c1"}`, func(p pagetest.Page) {
			click(t, p, "綁定")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			// A failed test must not leave the server waiting.
			answer := sync.OnceFunc(func() { close(release) })
			defer answer()
			p, rec := open(t, stub.Options{}, c.view, func(r call) (int, string, bool) {
				if r.method != c.method || r.path != c.path {
					return 0, "", false
				}
				<-release
				return 200, c.answer, true
			})
			c.start(p)
			for i, leave := range []func(){
				func() { press(t, p, ui.RoleButton, "關閉") },
				func() { p.Key(0, ui.KeyEscape); p.Settle(t) },
				func() { press(t, p, ui.RoleButton, "取消") },
			} {
				leave()
				if !shown.Peek() {
					t.Fatalf("way %d closed the dialog while its request ran: %q", i, p.Texts())
				}
			}
			answer()
			wait(t, p, "the answer", func() bool { return !shown.Peek() })
			if n := len(rec.sent(c.method, c.path)); n != 1 {
				t.Errorf("sent %d requests", n)
			}
		})
	}
}
