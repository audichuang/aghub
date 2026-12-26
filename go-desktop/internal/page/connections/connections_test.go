package connections

import (
	"encoding/base64"
	"errors"
	"net"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

const vmName = "開發虛擬機"

type harness struct {
	pagetest.Page
	fake *Fake
	m    *Manager
	vm   logic.Connection
}

// open shows the switcher and the gate over a store holding one remote, whose
// API is a second stub.
func open(t *testing.T, fake *Fake, extra func(*page.Env, *ui.Route)) *harness {
	t.Helper()
	remote := httptest.NewServer(stub.New(stub.Options{}))
	t.Cleanup(remote.Close)
	u, err := url.Parse(remote.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(u.Host)
	fake.Port, _ = strconv.Atoi(port)
	if fake.Version == "" {
		fake.Version = "2.44.3"
	}
	was := DefaultBackend
	DefaultBackend = fake
	t.Cleanup(func() { DefaultBackend = was })

	h := &harness{fake: fake}
	view := func(e *page.Env, r *ui.Route) {
		h.m = Mount(e, nil)
		h.m.Switcher()
		h.m.Gate(func() { ui.Text("READY " + e.Connection) })
		if extra != nil {
			extra(e, r)
		}
	}
	h.Page = pagetest.Open(t, "/", view, stub.Options{}, func(s *store.Store) error {
		var err error
		port := 2222
		h.vm, err = s.AddConnection(logic.Connection{
			Label: vmName, SSHTarget: "devbox", User: "deploy", Port: &port, RemoteAghubPath: "~/.local/bin/aghub-api",
		})
		return err
	})
	return h
}

// settle lets commands and requests answer. pagetest's waits for the agents,
// which a host that is not connected never reads.
func (h *harness) settle() {
	for range 25 {
		h.Advance(40 * time.Millisecond)
		time.Sleep(4 * time.Millisecond)
	}
}

func (h *harness) click(t *testing.T, label string) {
	t.Helper()
	if err := h.Click(label); err != nil {
		t.Fatalf("%v; shown: %q", err, h.Texts())
	}
	h.settle()
}

func (h *harness) see(t *testing.T, want ...string) {
	t.Helper()
	for _, w := range want {
		if !h.HasText(w) {
			t.Errorf("%q is not shown: %q", w, h.Texts())
		}
	}
}

func (h *harness) called(t *testing.T, want ...string) {
	t.Helper()
	calls := h.fake.Calls()
	for _, w := range want {
		if !slices.Contains(calls, w) {
			t.Errorf("%q was not called: %q", w, calls)
		}
	}
}

func count(calls []string, name string) (n int) {
	for _, c := range calls {
		if c == name || strings.HasPrefix(c, name+" ") {
			n++
		}
	}
	return n
}

// pick chooses a connection in the sidebar's switcher.
func (h *harness) pick(t *testing.T, label string) {
	t.Helper()
	h.click(t, "連線")
	h.click(t, label)
}

func TestSwitchAndDisconnect(t *testing.T) {
	hold := make(chan struct{})
	fake := &Fake{Hold: map[string]chan struct{}{"connect_remote": hold}}
	h := open(t, fake, nil)
	h.see(t, "READY local")

	h.pick(t, vmName)
	h.see(t, "正在連線到 "+vmName, "連線準備中", "devbox", "切回本機")
	if h.HasText("READY") {
		t.Error("the page shows before the remote answered")
	}
	h.called(t, "connect_remote "+h.vm.ID)
	h.Advance(longWait * time.Second)
	h.see(t, "通常代表遠端正在編譯或下載")

	close(hold)
	h.settle()
	h.see(t, "READY "+h.vm.ID)

	h.pick(t, "中斷連線")
	h.called(t, "disconnect_remote "+h.vm.ID)
	h.see(t, "READY local")
}

// The tokens go to a remote that takes them and nowhere else.
func TestGitTokensGoToCapableRemotesOnly(t *testing.T) {
	GitToken = func(source string) (*logic.ForwardedToken, error) {
		return &logic.ForwardedToken{Token: "T of " + source}, nil
	}
	t.Cleanup(func() { GitToken = nil })
	for _, capable := range []bool{true, false} {
		h := open(t, &Fake{Forwarding: capable}, nil)
		sent := func() string {
			header, err := logic.ForwardForSource(h.m.e.API, "o/r")
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := base64.StdEncoding.DecodeString(header)
			return string(raw)
		}
		if got := sent(); got != "" {
			t.Errorf("this machine is sent %s", got)
		}
		h.pick(t, vmName)
		h.see(t, "READY "+h.vm.ID)
		want := ""
		if capable {
			want = `{"o/r":{"token":"T of o/r","origin":null}}`
		}
		if got := sent(); got != want {
			t.Errorf("a remote with forwarding %v is sent %q", capable, got)
		}
		h.pick(t, "本機")
		if got := sent(); got != "" {
			t.Errorf("back on this machine it is sent %s", got)
		}
	}
}

func TestConnectErrorAndRetry(t *testing.T) {
	const reason = "ssh: connect to host devbox port 2222: No route to host"
	fake := &Fake{Err: map[string]error{"connect_remote": errors.New(reason)}}
	h := open(t, fake, nil)
	h.pick(t, vmName)
	h.see(t, "無法連線到 "+vmName, reason, "重試", "切回本機")

	fake.Set(func(f *Fake) { f.Err = nil })
	h.click(t, "重試")
	h.see(t, "READY "+h.vm.ID)
	if n := count(fake.Calls(), "connect_remote"); n != 2 {
		t.Errorf("connected %d times", n)
	}

	h.fake.Lose(h.vm.ID)
	h.settle()
	h.see(t, "READY local", "遠端連線已中斷，已切換到本機。", "重新連線")
	h.click(t, "重新連線")
	h.see(t, "READY "+h.vm.ID)
}

func TestWindowFocusChecksTheTunnel(t *testing.T) {
	fake := &Fake{Alive: true}
	h := open(t, fake, nil)
	h.pick(t, vmName)
	focus := func() {
		h.SetWindowActive(false)
		h.settle()
		h.SetWindowActive(true)
		h.settle()
	}
	focus()
	h.called(t, "remote_status "+h.vm.ID)
	h.see(t, "READY "+h.vm.ID)
	fake.Set(func(f *Fake) { f.Alive = false })
	focus()
	h.see(t, "READY local")
}

func TestIncompatibleRedeploy(t *testing.T) {
	old := "2.30.0"
	fake := &Fake{Err: map[string]error{
		"connect_remote": &Error{Payload: logic.RemotePayload{Kind: "incompatible", RemoteVersion: &old}},
	}}
	h := open(t, fake, nil)
	h.pick(t, vmName)
	h.see(t, incompatibleTitle, vmName+" 執行的是 aghub-api 2.30.0，但此桌面需要 2.44.3。")

	hint := "遠端是 linux/x86_64，這個版本無法部署。"
	fake.Set(func(f *Fake) {
		f.Err["force_redeploy_remote"] = &Error{Payload: logic.RemotePayload{Kind: "crossPlatformRedeploy", Hint: &hint}}
	})
	h.click(t, redeployText)
	h.see(t, redeployTitle, "這會用此桌面需要的版本覆寫遠端的 aghub-api（包含你自己的 fork），然後重新啟動並重新連線。要繼續嗎？")
	if count(fake.Calls(), "force_redeploy_remote") != 0 {
		t.Fatal("redeployed before the confirmation")
	}
	hold := make(chan struct{})
	fake.Set(func(f *Fake) { f.Hold = map[string]chan struct{}{"force_redeploy_remote": hold} })
	h.click(t, redeployConfirm)
	h.called(t, "force_redeploy_remote "+h.vm.ID)
	h.see(t, redeployRunning)
	close(hold)
	h.settle()
	h.see(t, hint)
	if h.HasText(redeployTitle) || h.HasText(redeployText) {
		t.Errorf("still offers what was refused: %q", h.Texts())
	}
}

func TestIncompatibleWithoutInstallSource(t *testing.T) {
	old := "2.30.0"
	fake := &Fake{NoSource: true, Err: map[string]error{
		"connect_remote": &Error{Payload: logic.RemotePayload{Kind: "incompatible", RemoteVersion: &old}},
	}}
	h := open(t, fake, nil)
	h.pick(t, vmName)
	h.see(t, noSourceText)
	if h.HasText(redeployText) {
		t.Error("offers a redeploy without anything to deploy")
	}
}

func (h *harness) manage(t *testing.T) {
	t.Helper()
	h.pick(t, "管理連線…")
	h.see(t, "管理連線", "新增連線")
}

// fill types into the field of that name, over what it holds.
func (h *harness) fill(t *testing.T, field, value string) {
	t.Helper()
	// A result scrolls the dialog to its foot, past the fields.
	h.Scroll(ui.Point{X: 600, Y: 400}, 0, -4000)
	h.settle()
	for _, a := range h.AccessAll() {
		if a.Name == field && a.Role == ui.RoleTextField && a.Bounds.W > 0 {
			h.ClickAt(a.Bounds.Center())
			pagetest.SelectAll(h.Tester)
			h.Type(value)
			h.Key(0, ui.KeyTab)
			h.settle()
			return
		}
	}
	t.Fatalf("no field %q: %q", field, h.Texts())
}

func TestDisconnectFromTheDialogGoesBackToLocal(t *testing.T) {
	fake := &Fake{Err: map[string]error{"disconnect_remote": errors.New("tunnel busy")}}
	h := open(t, fake, nil)
	h.pick(t, vmName)
	h.manage(t)
	h.click(t, "中斷連線")
	h.see(t, "tunnel busy", "READY "+h.vm.ID)

	fake.Set(func(f *Fake) { f.Err = nil })
	h.click(t, "中斷連線")
	h.called(t, "disconnect_remote "+h.vm.ID)
	h.see(t, "READY local")
	if len(h.stored(t)) != 1 {
		t.Error("disconnecting forgot the connection")
	}
}

func (h *harness) stored(t *testing.T) []logic.Connection {
	t.Helper()
	list, err := h.Env.Store.Connections()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestManageAddEditRemove(t *testing.T) {
	fake := &Fake{Hosts: []SSHConfigHost{{Alias: "ttnas", HostName: "ttnas.local"}}}
	h := open(t, fake, nil)
	h.manage(t)
	h.called(t, "list_ssh_config_hosts", "local_api_version")

	h.click(t, "儲存")
	h.see(t, "請填寫名稱。", "請填寫 SSH 主機。")
	if len(h.stored(t)) != 1 {
		t.Fatal("saved an invalid connection")
	}

	h.fill(t, "名稱", "NAS")
	h.click(t, "選擇別名")
	h.see(t, "SSH 別名", "ttnas.local")
	h.click(t, "ttnas")
	h.fill(t, "連接埠", "70000")
	h.click(t, "儲存")
	list := h.stored(t)
	if len(list) != 2 {
		// The number field clamps to its range as React Aria does.
		t.Fatalf("not saved: %q", h.Texts())
	}
	added := list[1]
	if added.Label != "NAS" || added.SSHTarget != "ttnas" || added.Port == nil || *added.Port != 65535 {
		t.Errorf("saved %+v", added)
	}
	h.see(t, "已新增連線。", "NAS", "ttnas")

	// The first row is the seeded remote.
	h.click(t, "編輯")
	h.see(t, "編輯連線")
	h.fill(t, "名稱", "改過的名稱")
	h.click(t, "儲存")
	if got := h.stored(t)[0]; got.ID != h.vm.ID || got.Label != "改過的名稱" || got.User != "deploy" {
		t.Errorf("updated to %+v", got)
	}
	h.see(t, "已更新連線。")

	h.click(t, "移除")
	if list := h.stored(t); len(list) != 1 || list[0].ID != added.ID {
		t.Errorf("after removing: %+v", list)
	}
	h.see(t, "已移除連線。")
	if count(fake.Calls(), "disconnect_remote") != 1 {
		t.Error("a tunnel still up in the background would outlive its connection")
	}
}

func TestRemovingTheActiveConnection(t *testing.T) {
	fake := &Fake{Err: map[string]error{"disconnect_remote": errors.New("tunnel busy")}}
	h := open(t, fake, nil)
	h.pick(t, vmName)
	h.manage(t)
	h.click(t, "移除")
	h.see(t, "移除連線失敗。", "tunnel busy")
	if len(h.stored(t)) != 1 {
		t.Fatal("forgot a connection whose tunnel is still up")
	}
	fake.Set(func(f *Fake) { f.Err = nil })
	h.click(t, "移除")
	h.see(t, "尚無遠端連線。", "READY local")
	if len(h.stored(t)) != 0 {
		t.Error("not removed")
	}
}

func TestTestAndReinstall(t *testing.T) {
	version := "2.30.0"
	hold := make(chan struct{})
	fake := &Fake{
		Result: TestResult{Reachable: true, APIPresent: true, APIVersion: &version, Message: "remote aghub-api 2.30.0 is older"},
		Hold:   map[string]chan struct{}{"reinstall_remote_api": hold},
	}
	h := open(t, fake, nil)
	h.manage(t)
	h.click(t, "編輯")
	h.click(t, "測試連線")
	sent := "id=" + h.vm.ID + " label=" + vmName + " sshTarget=devbox user=deploy port=2222 path=~/.local/bin/aghub-api"
	h.called(t, "test_connection "+sent)
	h.see(t, "測試結果", "此桌面需要 aghub-api 2.44.3", "連線正常", "已安裝 2.30.0，但此桌面需要 2.44.3")

	// A result says nothing of a form changed since.
	h.fill(t, "名稱", "別的名稱")
	if h.HasText("測試結果") {
		t.Error("a stale result stays")
	}

	h.click(t, "強制重新安裝")
	h.see(t, "強制重新安裝 aghub-api？")
	h.click(t, "重新安裝")
	h.see(t, "正在重新安裝遠端 aghub-api", "重新安裝中…")
	done := "3.0.0"
	fake.Set(func(f *Fake) {
		f.Result = TestResult{Reachable: true, APIPresent: true, APIVersion: &done, Compatible: true, InstallAttempted: true, InstallSucceeded: true}
	})
	close(hold)
	h.settle()
	h.see(t, "已重新安裝 aghub-api。", "已安裝並完成再次偵測")

	fake.Set(func(f *Fake) { f.Err = map[string]error{"test_connection": errors.New("boom")} })
	h.click(t, "測試連線")
	h.see(t, "測試失敗：boom")
}

func TestConnectionListLoadingAndFailure(t *testing.T) {
	h := open(t, &Fake{}, nil)
	if err := h.Env.Store.Set("connections", "not a list"); err != nil {
		t.Fatal(err)
	}
	h.Env.Switch(local) // reads everything anew
	h.Env.Serve(h.Env.API)
	h.settle()

	// A failed read is asked for again after a second, loading until then.
	loading := func() {
		t.Helper()
		if !slices.ContainsFunc(h.AccessAll(), func(a ui.AccessInfo) bool { return a.Name == "Loading" }) ||
			h.HasText("尚無遠端連線。") || h.HasText("重試") {
			t.Errorf("not loading: %q", h.Texts())
		}
	}
	failed := func() {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !h.HasText("重試") && time.Now().Before(deadline); {
			h.settle()
		}
		h.see(t, "發生錯誤", "重試")
		reason := func(s string) bool { return strings.Contains(s, `preference "connections"`) }
		if !slices.ContainsFunc(h.Texts(), reason) || h.HasText("尚無遠端連線。") {
			t.Errorf("no reason, or shown as empty: %q", h.Texts())
		}
	}
	h.manage(t)
	loading()
	failed()

	h.click(t, "重試")
	loading()
	failed()

	if err := h.Env.Store.Set("connections", []logic.Connection{h.vm}); err != nil {
		t.Fatal(err)
	}
	h.click(t, "重試")
	h.see(t, vmName, "devbox")
	if h.HasText("重試") {
		t.Errorf("the error stays: %q", h.Texts())
	}
}

func TestAliasReadFailureCanBeRetried(t *testing.T) {
	fake := &Fake{Err: map[string]error{"list_ssh_config_hosts": errors.New("permission denied")}}
	h := open(t, fake, nil)
	h.manage(t)
	h.see(t, "permission denied")
	if h.HasText("無別名") {
		t.Error("a failed read is shown as no aliases")
	}
	fake.Set(func(f *Fake) { f.Err, f.Hosts = nil, []SSHConfigHost{{Alias: "bastion"}} })
	h.click(t, "重試")
	h.see(t, "選擇別名")
}

func TestUnavailableBackend(t *testing.T) {
	fake := &Fake{Err: map[string]error{"connect_remote": ErrUnavailable}}
	h := open(t, fake, nil)
	h.pick(t, vmName)
	h.see(t, "無法連線到 "+vmName, "SSH: ")
}

func TestDirectoryPicker(t *testing.T) {
	fake := &Fake{Listing: map[string]DirectoryListing{
		"~":                  {Path: "/home/deploy", Entries: []DirectoryEntry{{Name: "..", Path: "/home"}, {Name: "專案資料夾", Path: "/home/deploy/專案資料夾"}}},
		"/home/deploy/專案資料夾": {Path: "/home/deploy/專案資料夾"},
	}}
	chosen := ""
	var show *ui.Signal[bool]
	h := open(t, fake, func(e *page.Env, _ *ui.Route) {
		show = ui.NewSignal(false)
		ui.Button("BROWSE").OnClick(func() { show.Set(true) })
		DirectoryPicker(e, show, func() string { return "" }, func(path string) { chosen = path })
	})
	h.pick(t, vmName)
	h.click(t, "BROWSE")
	h.called(t, "list_remote_directories "+h.vm.ID+" ~")
	h.see(t, "選擇遠端資料夾", "上一層", "專案資料夾")
	sized := false
	for _, a := range h.AccessAll() {
		if a.Name == "選擇遠端資料夾" && a.Role == ui.RoleDialog {
			sized = a.Bounds.H == 512
		}
	}
	if !sized {
		t.Error("the dialog is not as high as the React app's 512")
	}

	// Reading again leaves what is typed and not sent yet.
	h.fill(t, "專案路徑", "/typed/not/sent")
	h.click(t, "重新整理資料夾")
	h.see(t, "/typed/not/sent", "專案資料夾")
	if n := count(h.fake.Calls(), "list_remote_directories"); n != 2 {
		t.Errorf("%d listings asked for, not 2", n)
	}

	h.click(t, "專案資料夾")
	h.called(t, "list_remote_directories "+h.vm.ID+" /home/deploy/專案資料夾")
	h.see(t, "這裡沒有資料夾")

	fake.Set(func(f *Fake) {
		f.Err = map[string]error{"list_remote_directories": errors.New("cd: ~/nope: No such file or directory")}
	})
	h.fill(t, "專案路徑", "~/nope")
	h.click(t, "前往")
	h.see(t, "無法載入資料夾", "cd: ~/nope: No such file or directory")

	fake.Set(func(f *Fake) { f.Err = nil })
	h.fill(t, "專案路徑", "/home/deploy/專案資料夾")
	h.click(t, "前往")
	h.click(t, "選擇目前資料夾")
	if chosen != "/home/deploy/專案資料夾" || show.Peek() {
		t.Errorf("chose %q, open %v", chosen, show.Peek())
	}
}
