package app

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func parse(t *testing.T, path string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// A page or a tab of the settings that is added without an entry in the
// overview is one nobody finds there.
func TestEveryPageHasAFunction(t *testing.T) {
	a := openActions(t, nil)
	all := a.functions(func() {})
	reached := func(page string) bool {
		return slices.ContainsFunc(all, func(f function) bool {
			at, _ := url.Parse(f.href)
			return f.href != "" && logic.IsSidebarHrefActive(page, at.Path)
		})
	}
	pages := 0
	ast.Inspect(parse(t, "routes.go"), func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); !ok || sel.Sel.Name != "Match" {
			return true
		}
		pages++
		if lit, ok := call.Args[0].(*ast.BasicLit); ok {
			if page, _ := strconv.Unquote(lit.Value); !reached(page) {
				t.Errorf("no function goes to %s", page)
			}
		} else if name := call.Args[0].(*ast.SelectorExpr).Sel.Name; name != "ProjectRoute" || !slices.ContainsFunc(all, func(f function) bool { return f.id == "addProject" }) {
			// A project's page is reached by adding the project.
			t.Errorf("no function goes to %s", name)
		}
		return true
	})
	tabs := 0
	ast.Inspect(parse(t, "../page/settings/settings.go"), func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || spec.Names[0].Name != "tabIDs" {
			return true
		}
		for _, x := range spec.Values[0].(*ast.CompositeLit).Elts {
			tabs++
			tab, _ := strconv.Unquote(x.(*ast.BasicLit).Value)
			if !slices.ContainsFunc(all, func(f function) bool { return f.href == "/settings?tab="+tab }) {
				t.Errorf("no function goes to the settings tab %s", tab)
			}
		}
		return true
	})
	if pages < 10 || tabs < 5 {
		t.Fatalf("read %d pages and %d tabs", pages, tabs)
	}
	for _, lang := range []string{"en", "zh-Hans", "zh-Hant"} {
		table := i18n.Load(lang)
		names := map[string]bool{}
		for _, f := range all {
			for _, key := range []string{f.name, "functions." + f.id} {
				if !table.Has(key) {
					t.Errorf("%s has no %s", lang, key)
				}
			}
			if name := table.T(f.name); names[name] {
				t.Errorf("%s: two functions are called %q", lang, name)
			} else {
				names[name] = true
			}
		}
	}
}

func TestFindFunctions(t *testing.T) {
	a := openActions(t, nil)
	all := a.functions(func() {})
	for _, lang := range []string{"en", "zh-Hans", "zh-Hant"} {
		a.Model.t = i18n.Load(lang)
		for query, want := range map[string]string{
			"blocked": "network importFile", "proxy": "network", "backup": "repair importFile", "Restore": "repair importFile",
			"公司": "network importGit importFile", "擋": "network importFile", "挡": "network importFile",
			"公司網路擋住了": "network", "備份": "repair importFile", "还原": "repair importFile", "刪除": "several", "升級": "update",
			"dark mode": "appearance", "token": "integrations", "coverage": "coverage", "how to restore": "repair", "links": "repair",
			"sync": "update", "同步": "update", "打不開": "repair", "不能用": "repair", "看不到技能": "repair", "not working": "repair",
			"zzz": "", " ": "mcp welcome",
		} {
			var got []string
			for _, f := range a.findFunctions(all, query) {
				got = append(got, f.id)
			}
			for _, id := range strings.Fields(want) {
				if !slices.Contains(got, id) {
					t.Errorf("%s: %q finds %v, not %s", lang, query, got, id)
				}
			}
			if want == "" && len(got) > 0 {
				t.Errorf("%s: %q finds %v", lang, query, got)
			}
			if strings.TrimSpace(query) != "" && len(got) > 8 {
				t.Errorf("%s: %q finds nearly everything: %v", lang, query, got)
			}
		}
	}
	a.Model.t = zh
	if got := a.findFunctions(all, "修復"); len(got) == 0 || got[0].id != "repair" {
		t.Errorf("a word of the name does not come first: %v", got)
	}
}

// overviewKey opens the overview with the keyboard.
func (a actions) overviewKey() {
	a.t.Helper()
	a.Key(appMod(), ui.KeyK)
	a.settle()
	if !a.Focused(zh.T("functionsSearch")) {
		a.t.Fatal("the overview does not have the keyboard")
	}
}

// Every function works with the keyboard alone, from another page.
func TestEveryFunctionRuns(t *testing.T) {
	shows := map[string]string{
		"createSkill": zh.T("createCustomSkill"), "importFile": zh.T("importFromFile"), "importGit": zh.T("importFromGitRepository"),
		"several": zh.T("cancel"), "addProject": zh.T("projectPath"), "repair": zh.T("skillLayoutMigrateTitle"),
		"welcome": zh.T("onboardingWizardTitle"), "update": zh.T("updateAllSkills", "count", 1),
	}
	open := func(t *testing.T) actions {
		return openActions(t, func(m *Model) {
			if err := m.env.Store.SaveOnboardingProgress(logic.OnboardingProgress{HasSeenWelcome: true}); err != nil {
				t.Fatal(err)
			}
			if err := m.env.Store.Set(logic.HintsKey, logic.Hints{Off: true}); err != nil {
				t.Fatal(err)
			}
		}, ok("POST", "skills/repair", "repair-preview"))
	}
	pages := open(t)
	for _, f := range pages.functions(func() {}) {
		t.Run(f.id, func(t *testing.T) {
			// What opens over a page gets a window of its own.
			a := pages
			if f.run != nil {
				a = open(t)
			}
			a.t = t
			a.Navigate("/mcp")
			a.settle()
			a.overviewKey()
			a.Type(zh.T(f.name))
			a.settle()
			a.Key(0, ui.KeyEnter)
			a.settle()
			if a.HasText(zh.T("functionsNone")) || a.Focused(zh.T("functionsSearch")) {
				t.Fatal("the overview is still open")
			}
			if f.href != "" {
				if got := a.Location(); got != f.href {
					t.Errorf("at %s, want %s", got, f.href)
				}
				return
			}
			want, ok := shows[f.id]
			if !ok {
				t.Fatal("say what this one shows")
			}
			a.sees(want)
		})
	}
}

func TestOverviewIsAccessible(t *testing.T) {
	a := openActions(t, nil)
	a.press(zh.T("functionsTitle"))
	if _, ok := a.AccessByRole(ui.RoleDialog, zh.T("functionsTitle")); !ok {
		t.Error("the dialog has no name")
	}
	if _, ok := a.AccessByRole(ui.RoleComboBox, zh.T("functionsSearch")); !ok {
		t.Error("the field is not a named combo box")
	}
	option := func(f function) (ui.AccessInfo, bool) {
		all := a.AccessAll()
		i := slices.IndexFunc(all, func(n ui.AccessInfo) bool {
			return n.Name == zh.T(f.name) && n.Description == zh.T("functions."+f.id)
		})
		if i < 0 {
			return ui.AccessInfo{}, false
		}
		return all[i], true
	}
	all := a.functions(func() {})
	for i, f := range all {
		if i > 0 {
			a.Key(0, ui.KeyDown)
		}
		if n, ok := option(f); !ok || n.Offscreen || n.Bounds.H < 30 {
			t.Errorf("the keys do not bring %s into view: %+v", f.id, n)
		}
	}
	a.settle()
	a.Type("zzz")
	a.settle()
	a.sees(zh.T("functionsNone"))
	a.Key(0, ui.KeyEscape)
	a.settle()
	if _, ok := a.AccessByRole(ui.RoleDialog, zh.T("functionsTitle")); ok {
		t.Error("Escape leaves it open")
	}
}

// skillsOf answers the list with n skills of one agent.
func skillsOf(t *testing.T, agent string, n int) stub.SubagentsRule {
	t.Helper()
	var rows []api.SkillResponse
	for i := range n {
		rows = append(rows, api.SkillResponse{Name: fmt.Sprintf("only-%d", i), Agent: &agent})
	}
	b, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	return answer("GET", "agents/all/skills", string(b))
}

func TestHintOneAgent(t *testing.T) {
	a := openActions(t, nil, skillsOf(t, "claude", 6), answer("GET", "skills/check-updates", `{"results":[]}`), answer("POST", "skills/repair", "[]"))
	text := zh.T("hintOneAgent", "count", 6, "agent", "Claude Code")
	a.sees(text)
	a.press(zh.T("hintOneAgentOpen"))
	if got := a.Location(); got != "/coverage" {
		t.Errorf("it goes to %s", got)
	}
	a.Navigate("/skills")
	a.settle()
	a.press(zh.T("hintDismiss"))
	a.Navigate("/mcp")
	a.settle()
	a.Navigate("/skills")
	a.settle()
	if a.HasText(text) {
		t.Error("it is back after it was dismissed")
	}
}

func TestHintNoSource(t *testing.T) {
	a := openActions(t, nil, skillsOf(t, "claude", 6), answer("GET", "skills/check-updates", `{"results":[]}`), answer("POST", "skills/repair", "[]"),
		answer("GET", "skills/lock/global", `{"version":3,"skills":[],"lastSelectedAgents":[]}`))
	a.sees(zh.T("hintNoSource"))
	if a.HasText(zh.T("hintOneAgentOpen")) {
		t.Error("two hints show at once")
	}
	a.press(zh.T("menu.discoverSkills"))
	if got := a.Location(); got != "/skills-sh" {
		t.Errorf("it goes to %s", got)
	}
}

func TestHintsOffAndOn(t *testing.T) {
	a := openActions(t, nil, ok("POST", "skills/repair", "repair-preview"))
	broken, updates := zh.T("skillLayoutOutdatedRowHint", "count", 4), zh.T("updateAllSkills", "count", 1)
	a.sees(broken, updates)
	a.press(zh.T("hintDismiss")) // the first row
	if a.HasText(updates) || !a.HasText(broken) {
		t.Fatalf("dismissing one: %q", a.Texts())
	}
	toggle := func() {
		a.Navigate("/settings?tab=application")
		a.settle()
		n, ok := a.AccessByRole(ui.RoleSwitch, zh.T("hintsHeading"))
		if !ok {
			t.Fatal("no switch in the settings")
		}
		a.ClickAt(n.Bounds.Center())
		a.settle()
		a.Navigate("/skills")
		a.settle()
	}
	toggle()
	if a.HasText(broken) || a.HasText(updates) {
		t.Errorf("they show while off: %q", a.Texts())
	}
	toggle()
	a.sees(broken, updates)
}

// TestFunctionShots writes what it looks like, for a person to see.
func TestFunctionShots(t *testing.T) {
	dir := os.Getenv("AGHUB_SHOTS")
	if dir == "" {
		t.Skip("AGHUB_SHOTS is not set")
	}
	shot := func(a actions, name string) {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, a.Image()); err != nil {
			t.Fatal(err)
		}
	}
	noted := []stub.SubagentsRule{skillsOf(t, "claude", 6), answer("GET", "skills/check-updates", `{"results":[]}`), answer("POST", "skills/repair", "[]")}
	for _, look := range []struct {
		name  string
		dark  bool
		prefs ui.Preferences
	}{
		{name: "light"}, {name: "dark", dark: true},
		{name: "contrast", prefs: ui.Preferences{HighContrast: true}}, {name: "contrast-dark", dark: true, prefs: ui.Preferences{HighContrast: true}},
		{name: "text200", prefs: ui.Preferences{TextScale: 2}},
	} {
		set := func(a actions) {
			a.SetDark(look.dark)
			a.SetPreferences(look.prefs)
			a.settle()
		}
		a := openActions(t, nil, ok("POST", "skills/repair", "repair-preview"))
		set(a)
		shot(a, "rows-"+look.name)
		a.Scroll(ui.Point{X: 60, Y: 200}, 0, 400)
		a.settle()
		shot(a, "sidebar-end-"+look.name)
		a.overviewKey()
		shot(a, "overview-"+look.name)
		for range 9 {
			a.Key(0, ui.KeyDown)
		}
		a.settle()
		shot(a, "overview-down-"+look.name)
		a.Type("公司")
		a.settle()
		shot(a, "search-"+look.name)
		one := openActions(t, nil, noted...)
		set(one)
		shot(one, "one-agent-"+look.name)
		source := openActions(t, nil, append(slices.Clone(noted), answer("GET", "skills/lock/global", `{"version":3,"skills":[],"lastSelectedAgents":[]}`))...)
		set(source)
		shot(source, "no-source-"+look.name)
		source.Navigate("/settings?tab=application")
		source.settle()
		shot(source, "settings-"+look.name)
	}
}
