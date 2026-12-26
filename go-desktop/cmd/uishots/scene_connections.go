package main

import (
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/connections"
	"github.com/audichuang/aghub/go-desktop/internal/page/project"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

const connVM, connLong = "開發虛擬機", "繁體中文超長名稱的遠端開發機-用來確認清單與下拉選單在很窄的欄位裡會正確截斷"

// connRemote answers for the remote host's aghub-api.
var connRemote = sync.OnceValue(func() int {
	server := httptest.NewServer(stub.New(stub.Options{}))
	u, err := url.Parse(server.URL)
	if err != nil {
		panic(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		panic(err)
	}
	return port
})

func connFake() *connections.Fake {
	return &connections.Fake{
		Port: connRemote(), Version: "2.44.3", Alive: true,
		Hosts: []connections.SSHConfigHost{
			{Alias: "devbox", HostName: "192.168.1.20"}, {Alias: "ttnas", HostName: "ttnas.local"}, {Alias: "bastion"},
		},
	}
}

func connSeed(prefs *store.Store) error {
	port := 2222
	if _, err := prefs.AddConnection(logic.Connection{
		Label: connVM, SSHTarget: "devbox", User: "deploy", Port: &port, RemoteAghubPath: "~/.local/bin/aghub-api",
	}); err != nil {
		return err
	}
	_, err := prefs.AddConnection(logic.Connection{Label: connLong, SSHTarget: "build-server-with-a-very-long-host-name.internal.example.com"})
	return err
}

// connWait lets commands answer, which they do on goroutines.
func connWait(tt *ui.Tester) {
	for range 20 {
		tt.Advance(50 * time.Millisecond)
		time.Sleep(3 * time.Millisecond)
	}
}

type connStep func(*ui.Tester) error

func connClick(labels ...string) connStep {
	return func(tt *ui.Tester) error {
		for _, label := range labels {
			if err := tt.Click(label); err != nil {
				return err
			}
			connWait(tt)
		}
		return nil
	}
}

// connDown scrolls a dialog to its foot.
func connDown(tt *ui.Tester) error {
	tt.Scroll(ui.Point{X: 600, Y: 400}, 0, 4000)
	connWait(tt)
	return nil
}

// connClickLast presses the last element of that name.
func connClickLast(name string) connStep {
	return func(tt *ui.Tester) error {
		var found *ui.AccessInfo
		for _, a := range tt.AccessAll() {
			if a.Name == name && a.Role == ui.RoleButton {
				found = &a
			}
		}
		if found == nil {
			return errors.New("no button " + name)
		}
		tt.ClickAt(found.Bounds.Center())
		connWait(tt)
		return nil
	}
}

func connType(field, value string) connStep {
	return func(tt *ui.Tester) error {
		for _, a := range tt.AccessAll() {
			if a.Name == field && a.Role == ui.RoleTextField {
				tt.ClickAt(a.Bounds.Center())
				tt.Type(value)
				tt.Key(0, ui.KeyTab)
				connWait(tt)
				return nil
			}
		}
		return errors.New("no field " + field)
	}
}

var (
	connManage  = connClick("連線", "管理連線…")
	connConnect = connClick("連線", connVM)
	connFill    = []connStep{connType("名稱", connVM), connType("SSH 主機", "devbox")}
)

// connScene shows the app at the skills page over a fake SSH backend.
func connScene(name string, seed bool, change func(*connections.Fake), steps ...connStep) {
	scenes = append(scenes, scene{
		name: "connections-" + name, at: "/skills",
		prefs: func(prefs *store.Store) error {
			fake := connFake()
			if change != nil {
				change(fake)
			}
			connections.DefaultBackend = fake
			if seed {
				return connSeed(prefs)
			}
			return nil
		},
		act: func(_ *app.Model, tt *ui.Tester) error {
			for _, step := range steps {
				if err := step(tt); err != nil {
					return err
				}
			}
			// The pointer rests where it lights nothing up.
			tt.MoveTo(ui.Point{X: 600, Y: 20})
			connWait(tt)
			return nil
		},
	})
}

// connNoHosts matches the baselines of an empty store, which have no SSH alias.
func connNoHosts(f *connections.Fake) { f.Hosts = nil }

// connUnreadable is a connect scene over a store whose remotes cannot be read.
func connUnreadable(name string, steps ...connStep) {
	connScene(name, false, connNoHosts, steps...)
	sc := &scenes[len(scenes)-1]
	seed := sc.prefs
	sc.prefs = func(prefs *store.Store) error {
		if err := seed(prefs); err != nil {
			return err
		}
		return prefs.Set("connections", "not a list")
	}
}

// connAwaitRetry waits out the second ask a failed read gets.
func connAwaitRetry(tt *ui.Tester) error {
	for range 100 {
		if tt.HasText("重試") {
			return nil
		}
		connWait(tt)
	}
	return errors.New("the read did not fail")
}

func connForm(steps ...connStep) []connStep {
	return append(append([]connStep{connManage}, connFill...), steps...)
}

func init() {
	old := "2.30.0"
	result := func(change func(*connections.TestResult)) func(*connections.Fake) {
		return func(f *connections.Fake) {
			version := "2.44.3"
			f.Result = connections.TestResult{
				Reachable: true, APIPresent: true, APIVersion: &version, Compatible: true, Message: "aghub-api 2.44.3 is compatible",
			}
			change(&f.Result)
		}
	}
	fails := func(method string, err error) func(*connections.Fake) {
		return func(f *connections.Fake) { f.Err = map[string]error{method: err} }
	}
	holds := func(method string) func(*connections.Fake) {
		return func(f *connections.Fake) { f.Hold = map[string]chan struct{}{method: make(chan struct{})} }
	}
	incompatible := fails("connect_remote", &connections.Error{Payload: logic.RemotePayload{Kind: "incompatible", RemoteVersion: &old}})

	connScene("switcher", false, nil, connClick("連線"))
	connScene("switcher-remotes", true, nil, connClick("連線"))
	connScene("switcher-connected", true, nil, connConnect, connClick("連線"))
	connScene("manage-empty", false, connNoHosts, connManage)
	// The loading one asks again after the failure: it is loading for a second.
	connUnreadable("manage-load-error", connManage, connAwaitRetry)
	connUnreadable("manage-loading", connManage, connAwaitRetry, connClick("重試"))
	connScene("manage-list", true, nil, connManage)
	connScene("manage-invalid", false, connNoHosts, connManage, connClick("儲存"))
	connScene("manage-aliases", true, nil, connManage, connClick("選擇別名"))
	connScene("manage-edit", true, nil, connManage, connClickLast("編輯"))
	connScene("manage-testing", true, holds("test_connection"), connForm(connClick("測試連線"))...)
	connScene("manage-ok", true, result(func(*connections.TestResult) {}), connForm(connClick("測試連線"))...)
	connScene("manage-unreachable", true, result(func(r *connections.TestResult) {
		*r = connections.TestResult{Message: "ssh: connect to host devbox port 2222: Connection refused"}
	}), connForm(connClick("測試連線"))...)
	connScene("manage-incompatible", true, result(func(r *connections.TestResult) {
		r.APIVersion, r.Compatible, r.Message = &old, false, "remote aghub-api 2.30.0 is older than this desktop"
	}), connForm(connClick("測試連線"))...)
	connScene("manage-confirm", true, nil, connForm(connDown, connClick("強制重新安裝"))...)
	connScene("manage-reinstalling", true, holds("reinstall_remote_api"), connForm(connDown, connClick("強制重新安裝", "重新安裝"))...)
	connScene("pending", true, holds("connect_remote"), connConnect)
	connScene("error", true, fails("connect_remote", errors.New("ssh: connect to host devbox port 2222: No route to host")), connConnect)
	connScene("incompatible", true, incompatible, connConnect)
	connScene("incompatible-confirm", true, incompatible, connConnect, connClick("Force redeploy"))
	connScene("incompatible-redeploying", true, func(f *connections.Fake) {
		incompatible(f)
		holds("force_redeploy_remote")(f)
	}, connConnect, connClick("Force redeploy", "Redeploy"))
	connScene("incompatible-refused", true, func(f *connections.Fake) {
		incompatible(f)
		hint := "Install aghub-api on the VM with: cargo install aghub-api"
		f.Err["force_redeploy_remote"] = &connections.Error{Payload: logic.RemotePayload{Kind: "crossPlatformRedeploy", Hint: &hint}}
	}, connConnect, connClick("Force redeploy", "Redeploy"))
	connScene("incompatible-nosource", true, func(f *connections.Fake) {
		incompatible(f)
		f.NoSource = true
	}, connConnect)

	connPicker("picker", func(f *connections.Fake) {
		f.Listing = map[string]connections.DirectoryListing{"": {Path: "/home/deploy", Entries: []connections.DirectoryEntry{
			{Name: "..", Path: "/home"}, {Name: "src", Path: "/home/deploy/src"}, {Name: "專案資料夾", Path: "/home/deploy/專案資料夾"},
		}}}
	})
	connPicker("picker-error", fails("list_remote_directories", errors.New("cd: ~/nope: No such file or directory")))
	connPicker("picker-empty", func(f *connections.Fake) {
		f.Listing = map[string]connections.DirectoryListing{"": {Path: "/home/deploy/empty"}}
	})
}

// connPicker shows the directory picker over the app and the dialog that opens
// it, both another ticket's, on a connected remote.
func connPicker(name string, change func(*connections.Fake)) {
	connView("connections-"+name, func(prefs *store.Store) error {
		fake := connFake()
		change(fake)
		connections.DefaultBackend = fake
		return connSeed(prefs)
	}, func(model *app.Model) func(int) {
		env, under, open := model.Env(), ui.NewSignal(false), ui.NewSignal(false)
		model.View()
		project.CreateDialog(env, under)
		connections.DirectoryPicker(env, open, func() string { return "" }, func(string) {})
		ui.Current().Post(func() { connections.For(env).SetActive(env.Connections()[1].ID) })
		return func(frame int) {
			switch frame {
			case 15:
				under.Set(true)
			case 16:
				open.Set(true)
			}
		}
	})
}

// connView is a scene of the app at the skills page made by view, which may
// return what to do at each frame before the picture.
func connView(name string, seed func(*store.Store) error, view func(*app.Model) func(frame int)) {
	scenes = append(scenes, scene{name: name, view: func() func() {
		dir, err := os.MkdirTemp("", "aghub-uishots-")
		if err != nil {
			panic(err)
		}
		prefs := store.Open(filepath.Join(dir, "store.json"))
		if err := prefs.Migrate(); err != nil {
			panic(err)
		}
		if seed != nil {
			if err := seed(prefs); err != nil {
				panic(err)
			}
		}
		model := app.New(api.New("http://127.0.0.1:"+strconv.Itoa(connRemote())+"/api/v1"), i18n.Load("zh-Hant"), "", prefs)
		model.Navigate("/skills")
		return func() {
			c := ui.Current()
			ui.OnCleanup(func() { _ = os.RemoveAll(dir) })
			act := view(model)
			// A view has no act, and what it reads answers on goroutines: the
			// frames of the second before the picture give them time.
			frames := 0
			var tick func()
			tick = func() {
				time.Sleep(10 * time.Millisecond)
				frames++
				if act != nil {
					act(frames)
				}
				if frames < 30 {
					c.After(20*time.Millisecond, tick)
				}
			}
			tick()
		}
	}})
}
