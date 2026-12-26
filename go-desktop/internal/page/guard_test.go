package page_test

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func guardPage(t *testing.T, ask func(*page.Env)) (pagetest.Page, func()) {
	t.Helper()
	var env *page.Env
	p := pagetest.Open(t, "/", func(e *page.Env, _ *ui.Route) { env = e }, stub.Options{Page: "guard"}, nil)
	return p, func() {
		ask(env)
		for range 4 {
			p.Advance(200 * time.Millisecond)
		}
	}
}

func shot(t *testing.T, p pagetest.Page, name string) {
	t.Helper()
	dir := os.Getenv("AGHUB_SHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, p.Image()); err != nil {
		t.Fatal(err)
	}
}

// Nothing is picked to begin with, and the keys alone can pick and confirm.
func TestChooseEditedByKeyboard(t *testing.T) {
	var chosen []string
	p, ask := guardPage(t, func(e *page.Env) {
		e.ChooseEdited([]string{"pdf", "release\u202enotes"}, func(names []string) { chosen = names })
	})
	ask()
	// A name cannot reorder the words around it.
	if !p.HasText("releasenotes") {
		t.Fatalf("%q", p.Texts())
	}
	p.Key(0, ui.KeyEnter)
	ask = func() {}
	p.Advance(time.Second)
	if chosen != nil || p.HasText("覆蓋改過的技能") {
		t.Fatalf("Enter on the dialog: chose %v, %q", chosen, p.Texts())
	}

	p, ask = guardPage(t, func(e *page.Env) {
		e.ChooseEdited([]string{"pdf", "notes"}, func(names []string) { chosen = names })
	})
	ask()
	press := func(name string) {
		t.Helper()
		for range 12 {
			for _, a := range p.AccessAll() {
				if a.Focused && a.Name == name {
					p.Key(0, ui.KeySpace)
					p.Advance(time.Second)
					return
				}
			}
			p.Key(0, ui.KeyTab)
			p.Advance(100 * time.Millisecond)
		}
		t.Fatalf("Tab never reaches %q", name)
	}
	press("notes")
	press("覆蓋勾選的技能")
	if !slices.Equal(chosen, []string{"notes"}) {
		t.Errorf("chose %v", chosen)
	}
}

var stoppedSkills = []logic.Stopped{
	{Skill: "deploy-helper", Code: logic.CodeAuditBlocked, Findings: []api.Finding{
		{Rule: "download-exec", Severity: "block", File: "scripts/install.sh", Line: 2, Excerpt: "<download piped to a shell> **not bold** [not a link](x)"},
		{Rule: "a-newer-rule", Severity: "block", File: "bin/tool"},
	}},
	{Skill: "notes-sync", Code: logic.CodeAuditFailed},
}

// One dialog for all that was stopped, refused unless the user says otherwise,
// readable in every look.
func TestFindingsDialog(t *testing.T) {
	for name, prefs := range map[string]struct {
		dark bool
		p    ui.Preferences
	}{
		"light": {}, "dark": {dark: true}, "contrast": {p: ui.Preferences{HighContrast: true}},
		"contrast-dark": {dark: true, p: ui.Preferences{HighContrast: true}}, "text200": {p: ui.Preferences{TextScale: 2}},
	} {
		t.Run(name, func(t *testing.T) {
			installed := false
			p, ask := guardPage(t, func(e *page.Env) { e.AskFindings(stoppedSkills, func() { installed = true }) })
			p.SetDark(prefs.dark)
			p.SetPreferences(prefs.p)
			ask()
			shot(t, p, "findings-"+name)
			all := strings.Join(p.Texts(), "\n")
			for _, want := range []string{
				"有 2 個技能需要你決定", "deploy-helper", "notes-sync", "scripts/install.sh:2", "**not bold** [not a link](x)",
				"符合可疑跡象「a-newer-rule」。", "bin/tool", "檢查沒有跑完", "不能證明",
			} {
				if !strings.Contains(all, want) {
					t.Errorf("missing %q: %q", want, p.Texts())
				}
			}
			var focused string
			for _, a := range p.AccessAll() {
				if a.Focused {
					focused = a.Name
				}
			}
			// The safe answer has the focus and is on screen.
			if r, ok := p.Find("不要安裝"); focused != "不要安裝" || !ok || r.W == 0 {
				t.Errorf("focus on %q, button %v", focused, r)
			}
			p.Key(0, ui.KeyEscape)
			p.Advance(time.Second)
			if installed || p.HasText("有 2 個技能需要你決定") {
				t.Errorf("Escape: installed %v, %q", installed, p.Texts())
			}
		})
		t.Run(name+"-edited", func(t *testing.T) {
			p, ask := guardPage(t, func(e *page.Env) { e.AskEdited("deploy-helper", func() {}) })
			p.SetDark(prefs.dark)
			p.SetPreferences(prefs.p)
			ask()
			shot(t, p, "edited-"+name)
		})
	}
}
