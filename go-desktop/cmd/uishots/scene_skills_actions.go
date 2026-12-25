package main

// The actions of the installed skills page. A scene that needs a request
// refused, held back or answered otherwise sets the rules of skillNet, which
// stands between every client and the stub.

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func init() {
	const at = "/skills?skill=pdf"
	t := i18n.Load("zh-Hant")
	var net *stub.SubagentsNet
	var install sync.Once

	seed := func(prefs func(*store.Store) error, rules ...stub.SubagentsRule) func(*store.Store) error {
		return func(p *store.Store) error {
			install.Do(func() {
				net = stub.NewSubagentsNet(http.DefaultTransport)
				http.DefaultTransport = net
			})
			net.Set(rules...)
			if prefs != nil {
				return prefs(p)
			}
			return nil
		}
	}
	rule := func(method, path, body string) stub.SubagentsRule {
		return stub.SubagentsRule{Method: method, Path: path, Status: 200, Body: body}
	}
	answer := func(method, path, fixture string) stub.SubagentsRule {
		return rule(method, path, stub.SkillsFixture(fixture))
	}
	refused := func(method, path, why string) stub.SubagentsRule {
		return stub.SubagentsRule{Method: method, Path: path, Status: 400, Body: `{"error":"` + why + `","code":"INTERNAL"}`}
	}
	hold := func(method, path string) stub.SubagentsRule {
		return stub.SubagentsRule{Method: method, Path: path, Hold: true}
	}

	type step func(m *app.Model, tt *ui.Tester) error
	settled := func(tt *ui.Tester) { tt.Advance(500 * time.Millisecond) }
	// press clicks the last node named name, so a dialog's wins over the page's.
	press := func(name string) step {
		return func(m *app.Model, tt *ui.Tester) error {
			var found *ui.Rect
			for _, n := range tt.AccessAll() {
				if n.Name == name && n.Role != ui.RoleText && n.Bounds.W > 0 && !n.Disabled {
					found = &n.Bounds
				}
			}
			if found == nil {
				return fmt.Errorf("no %q in %q", name, tt.Texts())
			}
			tt.ClickAt(found.Center())
			settled(tt)
			return m.Settle(tt, func() bool { return true })
		}
	}
	// first clicks the first one, where the list's comes before the detail's.
	first := func(name string) step {
		return func(_ *app.Model, tt *ui.Tester) error {
			err := tt.Click(name)
			settled(tt)
			return err
		}
	}
	// shows waits for an answer to reach the screen.
	shows := func(text string) step {
		return func(_ *app.Model, tt *ui.Tester) error {
			for end := time.Now().Add(5 * time.Second); !tt.HasText(text); tt.Advance(50 * time.Millisecond) {
				if time.Now().After(end) {
					return fmt.Errorf("no %q in %q", text, tt.Texts())
				}
				time.Sleep(10 * time.Millisecond)
			}
			return nil
		}
	}
	act := func(steps ...step) func(*app.Model, *ui.Tester) error {
		return func(m *app.Model, tt *ui.Tester) error {
			for _, s := range steps {
				if err := s(m, tt); err != nil {
					return err
				}
			}
			return nil
		}
	}
	add := func(name string, prefs func(*store.Store) error, rules []stub.SubagentsRule, steps ...step) {
		scenes = append(scenes, scene{name: "skills-" + name, at: at, prefs: seed(prefs, rules...), act: act(steps...)})
	}
	with := func(rules ...stub.SubagentsRule) []stub.SubagentsRule { return rules }

	project := func(p *store.Store) error {
		_, err := p.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
		return err
	}
	tags := func(p *store.Store) error {
		return p.SetSkillTags(logic.SkillTags{"pdf": {"文件", "office", "weekly"}, "docx": {"文件"}})
	}
	needsCredential := rule("GET", "skills/check-updates", `{"results":[{"name":"pdf","scope":"global","status":"uncheckable","reason":"auth"}]}`)
	bindings := rule("GET", "credentials/source-bindings", "[]")
	preview := answer("POST", "skills/repair", "repair-preview")
	withheld := answer("GET", "skills/withheld", "withheld")

	// The page's own states, so this page's set of pictures is complete.
	add("selected", nil, nil)
	add("search", nil, nil, func(_ *app.Model, tt *ui.Tester) error {
		if err := tt.Focus(t.T("searchSkills")); err != nil {
			return err
		}
		tt.Type("doc")
		return nil
	})
	add("empty", nil, with(rule("GET", "agents/all/skills", "[]")))
	add("error", nil, with(refused("GET", "agents/all/skills", "無法讀取技能")))
	scenes = append(scenes, scene{name: "skills-loading", at: at, prefs: seed(nil, hold("GET", "agents/all/skills")), loading: true})
	add("delete", nil, nil, press(t.T("deleteSkill")))
	add("delete-holders-error", nil, with(refused("GET", "/holders", "無法讀取持有者")), press(t.T("deleteSkill")))
	add("delete-pending", nil, with(hold("DELETE", "skills/by-name")), press(t.T("deleteSkill")), press(t.T("deleteAll")))
	add("delete-failed", nil, with(refused("DELETE", "skills/by-name", "permission denied")), press(t.T("deleteSkill")), press(t.T("deleteAll")), shows("permission denied"))
	add("location-delete", nil, nil, first(t.T("delete")))
	add("tags", tags, nil, press(t.T("manageTags")))
	add("tagged-list", tags, nil)
	add("manage", nil, nil, press(t.T("manageAgents")))
	add("transfer", project, nil, press(t.T("transfer")))
	add("apply-pending", nil, with(hold("POST", "skills/apply-update")), press(t.T("apply")))
	add("update-all-partial", nil, nil, press(t.T("sourceUpdateAll")), shows(t.T("sourceUpdateSomeFailedOne", "count", 1)))
	add("refresh", nil, nil, first(t.T("refreshSkills")), shows(t.T("skillCheckCompleteWithUpdates", "count", 1)), func(_ *app.Model, tt *ui.Tester) error {
		// The press hid the tooltip until the pointer comes back.
		button, _ := tt.AccessByRole(ui.RoleButton, t.T("refreshSkills"))
		tt.MoveTo(ui.Point{})
		settled(tt)
		tt.MoveTo(button.Bounds.Center())
		return nil
	})
	add("multi", nil, nil, first(t.T("multiSelect")), first("docx"))
	add("bulk-delete", nil, nil, first(t.T("multiSelect")), first("docx"), press(t.T("deleteSelected")))
	add("bulk-agents", nil, nil, first(t.T("bulkManageGroupAgents")))
	add("add-menu", nil, nil, first(t.T("addSkill")))
	add("panel-seam", nil, nil, first(t.T("addSkill")), press(t.T("createCustomSkill")))
	add("credential-badge", nil, with(needsCredential))
	add("credential", nil, with(needsCredential, bindings, answer("GET", "/credentials", "credentials")), first(t.T("skillNeedsCredential")))
	add("credential-invalid", nil, with(needsCredential, bindings, rule("GET", "/credentials", "[]")), first(t.T("skillNeedsCredential")), press(t.T("createCredentialAndBind")), press(t.T("create")))
	add("sync", nil, nil, press(t.T("syncFromSource")))
	// The pointer stays where the button was, which is now over the result.
	away := func(_ *app.Model, tt *ui.Tester) error {
		tt.MoveTo(ui.Point{})
		settled(tt)
		return nil
	}
	add("sync-scanned", nil, nil, press(t.T("syncFromSource")), press(t.T("scanRepo")), away)
	add("sync-error", nil, with(refused("POST", "skills/git/scan", "repository not found")), press(t.T("syncFromSource")), press(t.T("scanRepo")), shows("repository not found"))
	add("migrate-row", nil, with(preview))
	add("migrate", nil, with(preview), press(t.T("skillLayoutPreviewMigration")))
	add("withheld-row", nil, with(withheld))
	add("withheld", nil, with(withheld), press(t.T("withheldSkillsReview")))
	long := answer("GET", "agents/all/skills", "long.skills")
	scenes = append(scenes, scene{name: "skills-long-names", at: "/skills", prefs: seed(nil, long)})
	// The sidecar of the scheduled check; only the installed app reads the
	// machine's own.
	add("background-news", nil, with(rule("GET", "skills/check-updates", `{"results":[]}`)), func(m *app.Model, tt *ui.Tester) error {
		dir, err := os.MkdirTemp("", "aghub-uishots-check-")
		if err != nil {
			return err
		}
		file := filepath.Join(dir, "skill-check-last.json")
		if err := os.WriteFile(file, []byte(`{"finishedAt":"2100-01-01T00:00:00Z","updateAvailable":3}`), 0o600); err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		m.ReadLastCheck(file)
		return shows(t.T("backgroundCheckFoundUpdates", "count", 3))(m, tt)
	})
}
