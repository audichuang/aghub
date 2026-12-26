package platform_test

import (
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	mygo "github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/deeplink"
	"github.com/audichuang/aghub/go-desktop/internal/page/onboarding"
	"github.com/audichuang/aghub/go-desktop/internal/platform"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func TestEveryEntryShowsItsPage(t *testing.T) {
	server := httptest.NewServer(stub.New(stub.Options{}))
	t.Cleanup(server.Close)
	prefs := store.Open(filepath.Join(t.TempDir(), "store.json"))
	if err := prefs.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := prefs.SaveOnboardingProgress(logic.OnboardingProgress{HasSeenWelcome: true}); err != nil {
		t.Fatal(err)
	}
	project, err := prefs.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
	if err != nil {
		t.Fatal(err)
	}
	table := i18n.Load("zh-Hant")
	m := app.New(api.New(server.URL+"/api/v1"), table, "", prefs)
	tt := ui.NewTester(m.View, 1200, 800)
	t.Cleanup(tt.Close)

	// shows waits for the page at the location, which holds marker, a text of
	// that page's data alone.
	shows := func(entry, at, marker string) {
		t.Helper()
		if err := m.Settle(tt, nil); err != nil {
			t.Fatalf("%s: %v", entry, err)
		}
		if got := m.Location(); got != at {
			t.Errorf("%s opened %s, want %s", entry, got, at)
		}
		if !tt.HasText(marker) {
			t.Errorf("%s: %q is not shown: %q", entry, marker, tt.Texts())
		}
		for _, text := range tt.Texts() {
			if strings.Contains(strings.ToLower(text), "not ported") {
				t.Errorf("%s shows %q", entry, text)
			}
		}
	}
	press := func(name string) {
		t.Helper()
		for _, a := range tt.AccessAll() {
			// The sidebar is the leftmost column.
			if a.Name == name && a.Bounds.X < 200 {
				tt.ClickAt(a.Bounds.Center())
				return
			}
		}
		t.Fatalf("no sidebar entry %q: %q", name, tt.Texts())
	}

	const (
		projectPage = "選擇一個資源檢視詳情"
		appearance  = "選擇你偏好的配色方案"
	)
	markers := map[string]string{
		"mcp": "context7", "inferenceProviders": "https://api.openai.com/v1", "skills": "anthropics/skills",
		"coverage": "cursor-only", "skillsSh": "algorithmic-art", "subAgents": "code-reviewer",
		"plugins": "obra/superpowers-marketplace",
	}
	if err := m.Settle(tt, nil); err != nil {
		t.Fatal(err)
	}
	for _, item := range logic.ResolveSidebarItems(logic.DefaultSidebarItems()) {
		press(table.T(item.LabelKey))
		marker, ok := markers[item.ID]
		if !ok {
			t.Fatalf("no marker for the sidebar entry %q", item.ID)
		}
		shows(item.ID, item.Href, marker)
	}
	press(table.T("settings"))
	shows("settings", "/settings", appearance)
	// The panel's replay reaches the welcome the window holds. Its clips are on
	// a CDN.
	open := onboarding.OpenVideo
	t.Cleanup(func() { onboarding.OpenVideo = open })
	onboarding.OpenVideo = func(string) (*ui.VideoPlayer, error) { return nil, errors.New("offline") }
	m.Navigate("/settings?tab=application")
	shows("application tab", "/settings?tab=application", "AkaraChen")
	welcome := table.T("onboardingWizardTitle")
	if err := tt.Click(table.T("showWelcome")); err != nil {
		t.Fatal(err)
	}
	if err := m.Settle(tt, nil); err != nil || !tt.HasText(welcome) {
		t.Fatalf("showWelcome: %v %q", err, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if err := m.Settle(tt, nil); err != nil || tt.HasText(welcome) {
		t.Fatalf("welcome stayed: %v", err)
	}
	press(project.Name)
	shows("project", "/projects/"+project.ID, projectPage)

	type want struct{ at, marker string }
	menu := map[string]want{
		table.T("menu.about"):          {"/settings?tab=application", "AkaraChen"},
		table.T("menu.settings"):       {"/settings", appearance},
		table.T("menu.discoverSkills"): {"/skills-sh", "algorithmic-art"},
		table.T("menu.manageMcp"):      {"/mcp", "context7"},
	}
	chosen := 0
	var walk func([]*mygo.MenuItem)
	walk = func(items []*mygo.MenuItem) {
		for _, item := range items {
			walk(item.Submenu)
			// Items of a system role, and Find, which nothing answers in the
			// React app either, have no Click.
			if item.Click == nil {
				continue
			}
			w, ok := menu[item.Label]
			if !ok {
				t.Fatalf("no expectation for the menu entry %q", item.Label)
			}
			chosen++
			item.Click(item, nil)
			shows(item.Label, w.at, w.marker)
		}
	}
	walk(platform.AppMenu(table, m.Navigate).Items())
	if chosen != len(menu) {
		t.Errorf("chose %d menu entries, want %d", chosen, len(menu))
	}

	// A deep link opens its import dialog over whatever page shows.
	t.Cleanup(deeplink.Clear)
	var links platform.Links
	links.Receive(logic.ParseDeepLink("aghub://import?type=skill&source=owner/repo&name=probe"))
	shows("deep link", "/mcp", "owner/repo")
}
