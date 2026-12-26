package project_test

import (
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// The whole window: the sidebar's "+" opens the dialog, and what it adds shows
// in the sidebar and opens from there.
func TestSidebarAddsAProject(t *testing.T) {
	pickFolder(t, "/Users/demo/工作區/新專案", nil)
	server := httptest.NewServer(stub.New(stub.Options{}))
	t.Cleanup(server.Close)
	prefs := store.Open(filepath.Join(t.TempDir(), "store.json"))
	// Past the first-run welcome, which covers the whole window.
	if err := prefs.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := prefs.SaveOnboardingProgress(logic.OnboardingProgress{HasSeenWelcome: true}); err != nil {
		t.Fatal(err)
	}
	table := i18n.Load("zh-Hant")
	m := app.New(api.New(server.URL+"/api/v1"), table, "", prefs)
	m.Navigate("/skills")
	tt := ui.NewTester(m.View, 1200, 800)
	t.Cleanup(tt.Close)
	settle := func() {
		t.Helper()
		if err := m.Settle(tt, nil); err != nil {
			t.Fatal(err)
		}
	}
	settle()
	press := func(name string) {
		t.Helper()
		// The last: a dialog draws over what has the same name.
		for _, a := range slices.Backward(tt.AccessAll()) {
			if a.Name == name && a.Role == ui.RoleButton && !a.Disabled {
				tt.ClickAt(a.Bounds.Center())
				settle()
				return
			}
		}
		t.Fatalf("no button %q: %q", name, tt.Texts())
	}

	press(table.T("addProject"))
	press(table.T("selectProjectFolder"))
	if err := m.Settle(tt, func() bool { return tt.HasText("/Users/demo/工作區/新專案") }); err != nil {
		t.Fatal(err)
	}
	press(table.T("create"))
	added, err := prefs.Projects(logic.LocalConnectionID)
	if err != nil || len(added) != 1 {
		t.Fatalf("stored %v, %v", added, err)
	}
	press("新專案")
	if want := "/projects/" + added[0].ID; m.Location() != want {
		t.Errorf("the added project opened %s, want %s", m.Location(), want)
	}
}
