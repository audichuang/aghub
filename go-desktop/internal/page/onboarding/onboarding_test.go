package onboarding

import (
	"errors"
	"image"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func TestMain(m *testing.M) {
	// The clips are on a CDN.
	OpenVideo = func(string) (*ui.VideoPlayer, error) { return nil, errors.New("offline") }
	m.Run()
}

type harness struct {
	*ui.Tester
	Env *page.Env
}

// settle lets reads answer and the waits for anchors run out their steps.
func (h *harness) settle() {
	for range 25 {
		h.Advance(80 * time.Millisecond)
		time.Sleep(4 * time.Millisecond)
	}
}

// open shows the onboarding over the parts of the frame its tours point at.
// Like the frame, it stays while the location changes.
func open(t *testing.T, seen bool, absent ...string) *harness {
	t.Helper()
	server := httptest.NewServer(stub.New(stub.Options{}))
	t.Cleanup(server.Close)
	prefs := store.Open(filepath.Join(t.TempDir(), "store.json"))
	if err := prefs.Migrate(); err != nil {
		t.Fatal(err)
	}
	if seen {
		if err := prefs.SaveOnboardingProgress(logic.OnboardingProgress{HasSeenWelcome: true}); err != nil {
			t.Fatal(err)
		}
	}
	env := page.NewEnv(i18n.Load("zh-Hant"), api.New(server.URL+"/api/v1"), prefs)
	tt := ui.NewTester(func() {
		kit.Themes(ui.Current())
		env.Mount()
		kit.Toasts("Close")
		Mount(env)
		// Narrow, as the sidebar is: a popover goes beside its target.
		ui.Column().Style(s.Align(s.Start)).Children(func() {
			for _, id := range []string{
				"sidebar", "nav-mcp", "nav-skills", "nav-settings", "project-add", "project-resources", "project-search",
				"project-add-resource", "project-detail-panel", "project-multi-select",
			} {
				if !slices.Contains(absent, id) {
					page.TourAnchor(env, id, ui.Button(id))
				}
			}
		})
	}, 1200, 800)
	t.Cleanup(tt.Close)
	h := &harness{Tester: tt, Env: env}
	h.settle()
	return h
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

func (h *harness) progress(t *testing.T) logic.OnboardingProgress {
	t.Helper()
	p, err := h.Env.Store.OnboardingProgress()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

const welcomeTitle = "歡迎使用 Aghub"

func TestWelcomeOnceAndDismissed(t *testing.T) {
	h := open(t, false)
	h.see(t, welcomeTitle, "這段影片在這台機器上無法播放，導覽不受影響。")
	h.Key(0, ui.KeyEscape)
	h.settle()
	if h.HasText(welcomeTitle) || !h.progress(t).HasSeenWelcome {
		t.Errorf("open %v, progress %+v", h.HasText(welcomeTitle), h.progress(t))
	}
	if open(t, true).HasText(welcomeTitle) {
		t.Error("shown again")
	}
}

// clip is a video of one long frame that counts how often it was closed.
type clip struct{ closed *atomic.Int32 }

func (c clip) Next() (ui.VideoFrame, error) {
	return ui.VideoFrame{Image: image.NewRGBA(image.Rect(0, 0, 2, 2)), Duration: time.Hour}, nil
}
func (c clip) Rewind() error { return nil }
func (c clip) Close() error  { c.closed.Add(1); return nil }

// The player holds decoded pictures: it goes while the window shows nothing,
// and with the dialog.
func TestClipIsReleasedOutOfSight(t *testing.T) {
	opened, closed := 0, new(atomic.Int32)
	hidden := ui.NewSignal(false)
	video, windowHidden := OpenVideo, WindowHidden
	t.Cleanup(func() { OpenVideo, WindowHidden = video, windowHidden })
	OpenVideo = func(string) (*ui.VideoPlayer, error) {
		opened++
		return ui.NewVideoPlayer(clip{closed})
	}
	WindowHidden = func(*ui.Context) ui.Reader[bool] { return hidden }
	h := open(t, false)
	expect := func(when string, wantOpened int, wantClosed int32) {
		t.Helper()
		// A player closes its decoder on a goroutine of its own.
		for deadline := time.Now().Add(5 * time.Second); closed.Load() < wantClosed && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		if opened != wantOpened || closed.Load() != wantClosed {
			t.Fatalf("%s: opened %d closed %d, want %d and %d", when, opened, closed.Load(), wantOpened, wantClosed)
		}
	}
	expect("shown", 1, 0)
	hidden.Set(true)
	h.settle()
	expect("hidden", 1, 1)
	hidden.Set(false)
	h.settle()
	expect("shown again", 2, 1)
	h.Key(0, ui.KeyEscape)
	h.settle()
	expect("dialog closed", 2, 2)
}

func TestWizardIntoTheTours(t *testing.T) {
	h := open(t, false)
	h.click(t, "下一步")
	h.click(t, "下一步")
	h.click(t, "開始使用")
	h.see(t, "第 1 步，共 4 步")
	h.click(t, "下一步")
	h.see(t, "第 2 步，共 4 步")
	h.click(t, "返回")
	h.see(t, "第 1 步，共 4 步")
	for range 3 {
		h.click(t, "下一步")
	}
	h.click(t, "繼續")
	if p := h.progress(t); !p.CompletedTours.ProductMap {
		t.Errorf("progress %+v", p)
	}
}

func TestProjectTourAndSetupGuide(t *testing.T) {
	h := open(t, true)
	StartProjectTour(h.Env)
	h.settle()
	projects := h.Env.Projects()
	if len(projects) == 0 {
		// No project: the guide points at adding one, then the tour follows.
		h.see(t, "完成")
		if _, err := h.Env.Store.AddProject(logic.LocalConnectionID, "demo", "/srv/demo"); err != nil {
			t.Fatal(err)
		}
		h.Env.Queries.ProjectsChanged(logic.LocalConnectionID)
		h.settle()
		h.settle()
	}
	h.see(t, "第 1 步，共 5 步")
	for range 4 {
		h.click(t, "下一步")
	}
	h.click(t, "開始使用")
	if p := h.progress(t); !p.CompletedTours.ProjectWorkflow {
		t.Errorf("progress %+v", p)
	}
}

// Leaving the guide does not give up on the first project: its text promises the
// tour goes on once there is one.
func TestGuideLeftThenFirstProject(t *testing.T) {
	for name, leave := range map[string]func(*testing.T, *harness){
		"done":   func(t *testing.T, h *harness) { h.click(t, "完成") },
		"escape": func(t *testing.T, h *harness) { h.Key(0, ui.KeyEscape); h.settle() },
	} {
		t.Run(name, func(t *testing.T) {
			h := open(t, true)
			StartProjectTour(h.Env)
			h.settle()
			h.see(t, "完成")
			leave(t, h)
			if h.HasText("完成") {
				t.Fatalf("the guide stays: %q", h.Texts())
			}
			if _, err := h.Env.Store.AddProject(logic.LocalConnectionID, "demo", "/srv/demo"); err != nil {
				t.Fatal(err)
			}
			h.Env.Queries.ProjectsChanged(logic.LocalConnectionID)
			h.settle()
			h.settle()
			h.see(t, "第 1 步，共 5 步")
		})
	}
}

func TestEscapeLeavesATour(t *testing.T) {
	h := open(t, true)
	StartProductTour(h.Env)
	h.settle()
	h.see(t, "第 1 步，共 4 步")
	h.Key(0, ui.KeyEscape)
	h.settle()
	if h.HasText("第 1 步，共 4 步") || h.progress(t).CompletedTours.ProductMap {
		t.Errorf("still touring, or counted as done: %q", h.Texts())
	}
}

func TestMissingTargetIsTold(t *testing.T) {
	h := open(t, true, "sidebar")
	StartProductTour(h.Env)
	h.Advance(6 * time.Second)
	h.settle()
	h.see(t, "發生錯誤")
}
