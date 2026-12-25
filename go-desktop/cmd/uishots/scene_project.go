package main

// A project's page and the dialog that adds a project.

import (
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/project"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func init() {
	const long = "公司內部知識庫搜尋（正式環境・含簡體與繁體索引，僅供查詢不可寫入）"
	tr := i18n.Load("zh-Hant")
	var net *stub.SubagentsNet
	var install sync.Once
	var id string

	answer := func(method, path, fixture string) stub.SubagentsRule {
		return stub.SubagentsRule{Method: method, Path: path, Status: 200, Body: stub.ProjectFixture(fixture)}
	}
	refuse := func(method, path, why string) stub.SubagentsRule {
		return stub.SubagentsRule{Method: method, Path: path, Status: 500, Body: `{"error":"` + why + `","code":"INTERNAL"}`}
	}
	hold := func(method, path string) stub.SubagentsRule {
		return stub.SubagentsRule{Method: method, Path: path, Hold: true}
	}

	type step func(m *app.Model, tt *ui.Tester) error
	at := func(name string, roles ...ui.AccessRole) step {
		return func(_ *app.Model, tt *ui.Tester) error {
			var found *ui.AccessInfo
			for _, n := range tt.AccessAll() {
				for _, role := range roles {
					if n.Role == role && n.Name == name && n.Bounds.W > 0 {
						found = &n
					}
				}
			}
			if found == nil {
				return fmt.Errorf("no %v %q in %q", roles, name, tt.Texts())
			}
			tt.ClickAt(found.Bounds.Center())
			tt.Advance(500 * time.Millisecond)
			return nil
		}
	}
	click := func(name string) step {
		return func(_ *app.Model, tt *ui.Tester) error {
			err := tt.Click(name)
			tt.Advance(500 * time.Millisecond)
			return err
		}
	}
	press := func(key string) step {
		return at(tr.T(key), ui.RoleButton) //keys: multiSelect deleteSelected cancel editTooltip skillLayoutReview refreshResources addProject create selectProjectFolder addToAgent transfer
	}
	add := func(key string) []step {
		return []step{click(tr.T("add")), click(tr.T(key))} //keys: manualCreation importFromJson createSubAgent
	}
	// shows waits for an answer to reach the screen.
	shows := func(text string) step {
		return func(_ *app.Model, tt *ui.Tester) error {
			for range 800 {
				tt.Advance(50 * time.Millisecond)
				if tt.HasText(text) {
					return nil
				}
				time.Sleep(10 * time.Millisecond)
			}
			return fmt.Errorf("no %q in %q", text, tt.Texts())
		}
	}
	set := func(rules ...stub.SubagentsRule) step {
		return func(*app.Model, *ui.Tester) error {
			net.Set(rules...)
			return nil
		}
	}

	type shot struct {
		rules []stub.SubagentsRule
		steps []step
		// held is that what is asked for never answers.
		held bool
		// pick is what the folder picker answers.
		pick func() (string, error)
		// nowhere stays off the project's page.
		nowhere bool
	}
	shoot := func(name string, sh shot) {
		scenes = append(scenes, scene{
			name: "project-" + name, at: "/projects/none",
			prefs: func(p *store.Store) error {
				install.Do(func() {
					net = stub.NewSubagentsNet(http.DefaultTransport)
					http.DefaultTransport = net
				})
				net.Set(sh.rules...)
				project.PickFolder = sh.pick
				added, err := p.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
				id = added.ID
				return err
			},
			act: func(m *app.Model, tt *ui.Tester) error {
				if !sh.nowhere {
					m.Navigate("/projects/" + id)
					if sh.held {
						for range 10 {
							tt.Advance(100 * time.Millisecond)
							time.Sleep(10 * time.Millisecond)
						}
					} else if err := m.Settle(tt, nil); err != nil {
						return err
					}
				}
				for _, s := range sh.steps {
					if err := s(m, tt); err != nil {
						return err
					}
				}
				return nil
			},
		})
	}
	page := func(name string, steps ...step) { shoot(name, shot{steps: steps}) }

	nothing := []stub.SubagentsRule{
		answer("GET", "all/mcps", "mcps.empty"), answer("GET", "all/skills", "skills.empty"),
		answer("GET", "all/sub-agents", "sub-agents.empty"), answer("GET", "lock/project", "lock.empty"),
		answer("POST", "skills/repair", "repair.empty"),
	}
	page("list")
	shoot("loading", shot{held: true, rules: []stub.SubagentsRule{
		hold("GET", "all/mcps"), hold("GET", "all/skills"), hold("GET", "all/sub-agents"),
	}})
	shoot("empty", shot{rules: nothing})
	shoot("error", shot{rules: []stub.SubagentsRule{refuse("GET", "all/mcps", "failed to read .mcp.json: Permission denied")}})
	shoot("notfound", shot{nowhere: true})
	page("add-menu", click(tr.T("add")))
	page("mcp-detail", click("postgres"))
	page("mcp-long", click(long))
	page("mcp-edit", click("postgres"), press("editTooltip"))
	page("mcp-create", add("manualCreation")...)
	page("mcp-import", add("importFromJson")...)
	page("mcp-manage", click("postgres"), press("addToAgent"))
	transfer := []step{click("postgres"), press("transfer"), click(tr.T("selectScopePlaceholder"))}
	page("mcp-transfer", transfer...)
	// Claude Code has the server there already.
	shoot("mcp-transfer-global", shot{
		rules: []stub.SubagentsRule{answer("GET", "all/mcps?scope=global", "mcps")},
		steps: append(transfer, click(tr.T("globalScope")), shows("Codex")),
	})
	page("subagent-detail", click("code-reviewer"))
	page("subagent-create", add("createSubAgent")...)
	page("skill-detail", click("deploy"))
	page("stale", set(refuse("GET", "all/skills", "failed to read /Users/demo/demo-app/.claude/skills")),
		press("refreshResources"), shows("failed to read /Users/demo/demo-app/.claude/skills"))

	checked := []step{press("multiSelect"), click("postgres"), click("deploy")}
	page("multiselect", checked...)
	dialog := append(checked, press("deleteSelected"), shows(tr.T("bulkDeleteUnmanagedTitle")))
	page("bulk-delete", dialog...)
	shoot("bulk-delete-pending", shot{rules: []stub.SubagentsRule{hold("DELETE", "/")}, steps: append(dialog, press("deleteSelected"))})
	shoot("bulk-delete-partial", shot{
		rules: []stub.SubagentsRule{refuse("DELETE", "agents/codex/", "Permission denied (os error 13)")},
		steps: append(dialog, press("deleteSelected"), shows("Permission denied (os error 13)")),
	})
	shoot("bulk-delete-unread", shot{
		rules: []stub.SubagentsRule{refuse("GET", "/holders", "cannot read the skill lock")},
		steps: append(checked, press("deleteSelected"), shows("cannot read the skill lock")),
	})

	review := []step{press("skillLayoutReview")}
	apply := at(tr.T("skillLayoutApplyN", "count", 2), ui.RoleButton)
	page("migrate", review...)
	page("migrate-done", append(review, set(answer("POST", "skills/repair", "repair.done")), apply,
		shows(tr.T("skillRepairOutcome_done_migrated")))...)
	shoot("migrate-pending", shot{steps: append(review, set(hold("POST", "skills/repair")), apply)})
	// The apply fails and the preview after it still answers.
	applyFails := refuse("POST", "skills/repair", "disk full")
	applyFails.Sent = `"dry_run":false`
	page("migrate-error", append(review, set(applyFails), apply,
		shows(tr.T("skillLayoutMigrateFailed", "message", "disk full")))...)
	// Neither answers: the dialog says why, where React's goes empty. The
	// preview is retried a real second later, and the toast has to outlast it.
	wait := func(*app.Model, *ui.Tester) error {
		time.Sleep(1500 * time.Millisecond)
		return nil
	}
	page("migrate-error-unread", append(review, set(refuse("POST", "skills/repair", "disk full")), apply,
		shows(tr.T("skillLayoutMigrateFailed", "message", "disk full")), wait, shows(tr.T("retry")))...)
	shoot("preview-error", shot{rules: []stub.SubagentsRule{refuse("POST", "skills/repair", "cannot preview the layout")}})

	projectRemoteScenes()
	open := press("addProject")
	picked := func() (string, error) { return "/Users/demo/工作區/新專案", nil }
	shoot("new", shot{steps: []step{open}})
	shoot("new-invalid", shot{steps: []step{open, press("create")}})
	shoot("new-filled", shot{pick: picked, steps: []step{open, press("selectProjectFolder"), shows("/Users/demo/工作區/新專案")}})
	shoot("new-unpicked", shot{
		pick:  func() (string, error) { return "", errors.New("the folder picker could not be opened") },
		steps: []step{open, press("selectProjectFolder"), shows("the folder picker could not be opened")},
	})
}
