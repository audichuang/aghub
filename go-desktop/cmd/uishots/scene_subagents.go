package main

// The sub-agents page. A scene that needs a request refused or held back sets
// the rules of net, which stands between every client and the stub.

import (
	"fmt"
	"net/http"
	"runtime"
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
	const at = "/sub-agents"
	const long = "release-notes-writer-for-every-package-in-the-monorepo-including-the-desktop-app"
	tr := i18n.Load("zh-Hant")
	var net *stub.SubagentsNet
	var install sync.Once

	// seed installs net with rules, and the project the transfer scenes copy to.
	seed := func(project bool, rules ...stub.SubagentsRule) func(*store.Store) error {
		return func(p *store.Store) error {
			install.Do(func() {
				net = stub.NewSubagentsNet(http.DefaultTransport)
				http.DefaultTransport = net
			})
			net.Set(rules...)
			if !project {
				return nil
			}
			_, err := p.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
			return err
		}
	}
	answer := func(method, path, fixture string) stub.SubagentsRule {
		return stub.SubagentsRule{Method: method, Path: path, Status: 200, Body: stub.SubagentsFixture(fixture)}
	}
	refuse := func(method, path, why string) stub.SubagentsRule {
		return stub.SubagentsRule{Method: method, Path: path, Status: 500, Body: `{"error":"` + why + `","code":"INTERNAL"}`}
	}
	hold := func(method, path string) stub.SubagentsRule {
		return stub.SubagentsRule{Method: method, Path: path, Hold: true}
	}
	there := answer("GET", "scope=project", "list.project")

	type step func(tt *ui.Tester) error
	// node is the last one of name in one of roles: a dialog's over the page's.
	node := func(tt *ui.Tester, name string, roles ...ui.AccessRole) (found ui.AccessInfo, err error) {
		err = fmt.Errorf("no %v %q in %q", roles, name, tt.Texts())
		for _, n := range tt.AccessAll() {
			for _, role := range roles {
				if n.Role == role && n.Name == name && n.Bounds.W > 0 {
					found, err = n, nil
				}
			}
		}
		return found, err
	}
	at1 := func(name string, roles ...ui.AccessRole) step {
		return func(tt *ui.Tester) error {
			n, err := node(tt, name, roles...)
			if err == nil {
				tt.ClickAt(n.Bounds.Center())
				tt.Advance(500 * time.Millisecond)
			}
			return err
		}
	}
	click := func(name string) step {
		return func(tt *ui.Tester) error {
			err := tt.Click(name)
			tt.Advance(500 * time.Millisecond)
			return err
		}
	}
	press := func(key string) step {
		return at1(tr.T(key), ui.RoleButton) //keys: createSubAgent editSubAgent save deleteSubAgent addToAgent applyChanges transfer
	}
	pick := func(agent string) step { return at1(agent, ui.RoleListItem, ui.RoleCheckBox) }
	fill := func(key, text string) step {
		return func(tt *ui.Tester) error {
			if err := at1(tr.T(key), ui.RoleTextField)(tt); err != nil { //keys: subAgentName subAgentDescription subAgentInstruction
				return err
			}
			mod := ui.Ctrl
			if runtime.GOOS == "darwin" {
				mod = ui.Super
			}
			tt.Key(mod, ui.KeyA)
			if text == "" {
				tt.Key(0, ui.KeyBackspace)
			} else {
				tt.Type(text)
			}
			tt.Advance(200 * time.Millisecond)
			return nil
		}
	}
	// shows waits for an answer to reach the screen.
	shows := func(text string) step {
		return func(tt *ui.Tester) error {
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
	do := func(steps ...step) func(*app.Model, *ui.Tester) error {
		return func(_ *app.Model, tt *ui.Tester) error {
			for _, s := range steps {
				if err := s(tt); err != nil {
					return err
				}
			}
			return nil
		}
	}
	add := func(name string, project bool, rules []stub.SubagentsRule, steps ...step) {
		scenes = append(scenes, scene{name: "subagents-" + name, at: at, prefs: seed(project, rules...), act: do(steps...)})
	}
	rules := func(r ...stub.SubagentsRule) []stub.SubagentsRule { return r }

	scenes = append(scenes,
		scene{name: "subagents-empty", at: at, prefs: seed(false), stub: stub.Options{Empty: true}},
		scene{name: "subagents-loading", at: at, prefs: seed(false), stub: stub.Options{Delay: time.Hour}, loading: true},
		scene{name: "subagents-error", at: at, prefs: seed(false), stub: stub.Options{Broken: "agents/all/sub-agents"}},
	)
	add("list", false, nil)
	add("nomatch", false, nil, func(tt *ui.Tester) error {
		err := tt.Focus(tr.T("searchSubAgents"))
		tt.Type("zzz")
		return err
	})
	add("detail", false, nil, click("code-reviewer"))
	add("detail-open", false, nil, click("code-reviewer"), click(tr.T("subAgentInstruction")))
	add("detail-long", false, nil, click(long), click(tr.T("subAgentInstruction")))

	create := press("createSubAgent")
	filled := []step{
		create,
		fill("subAgentName", "doc-writer"),
		fill("subAgentDescription", "撰寫並維護專案文件。"),
		fill("subAgentInstruction", "Write the docs.\nKeep them short."),
	}
	add("create", false, nil, create)
	add("create-invalid", false, nil, create, pick("Claude Code"), press("createSubAgent"))
	add("create-pending", false, rules(hold("POST", "sub-agents")),
		append(filled, press("createSubAgent"), shows(tr.T("creating")))...)
	add("create-error", false, rules(refuse("POST", "agents/codex/", "Permission denied (os error 13)")),
		append(filled, pick("Codex"), press("createSubAgent"),
			shows(tr.T("batchCreateSucceededOn", "agents", "Claude Code")[:6]))...)

	edit := []step{click("test-writer"), press("editSubAgent")}
	add("edit", false, nil, edit...)
	add("edit-invalid", false, nil, append(edit, fill("subAgentName", ""), fill("subAgentDescription", ""), press("save"))...)
	add("edit-pending", false, rules(hold("PUT", "sub-agents")), append(edit, press("save"), shows(tr.T("saving")))...)

	const denied = "Permission denied (os error 13)"
	failed := tr.T("updateSubAgentError")
	add("edit-error", false, rules(refuse("PUT", "sub-agents", denied)),
		append(edit, press("save"), shows(failed))...)
	// Claude Code is written, Codex is not.
	add("edit-partial", false, rules(refuse("PUT", "/agents/codex/", denied)),
		click("code-reviewer"), press("editSubAgent"), press("save"), shows(failed))

	remove := []step{click("code-reviewer"), press("deleteSubAgent")}
	add("delete", false, nil, remove...)
	gone := append(remove, press("deleteSubAgent"), shows("項刪除失敗"))
	add("delete-error", false, rules(refuse("DELETE", "sub-agents", denied)), gone...)
	add("delete-partial", false, rules(refuse("DELETE", "/agents/codex/", denied)), gone...)
	add("delete-pending", false, rules(hold("DELETE", "sub-agents")), append(remove, press("deleteSubAgent"))...)
	// The list cannot be read again after a delete.
	add("refetch-error", false, nil, append(remove, func(*ui.Tester) error {
		net.Set(refuse("GET", "sub-agents", "failed to read /Users/demo/.claude/agents: Permission denied"))
		return nil
	}, press("deleteSubAgent"), shows("failed to read /Users/demo/.claude/agents: Permission denied"))...)

	manage := []step{click("test-writer"), press("addToAgent")}
	add("manage", false, nil, manage...)
	add("manage-changes", false, nil, append(manage, pick("Codex"), pick("Claude Code"))...)
	add("manage-pending", false, rules(hold("POST", "reconcile")), append(manage, pick("Codex"), press("applyChanges"))...)
	add("manage-partial", false, rules(answer("POST", "reconcile", "reconcile.partial")),
		click("code-reviewer"), press("addToAgent"), pick("Claude Code"), press("applyChanges"),
		shows("Permission denied (os error 13)"))
	add("manage-error", false, rules(refuse("POST", "reconcile", "failed to write /Users/demo/.codex: "+denied)),
		append(manage, pick("Codex"), press("applyChanges"), shows("failed to write /Users/demo/.codex: "+denied))...)

	transfer := []step{click("code-reviewer"), press("transfer")}
	choose := append(transfer, click(tr.T("selectScopePlaceholder")), click("demo-app"))
	add("transfer-nowhere", false, nil, transfer...)
	add("transfer", true, rules(there), transfer...)
	add("transfer-menu", true, rules(there), append(transfer, click(tr.T("selectScopePlaceholder")))...)
	add("transfer-select", true, rules(there), append(choose, pick("Codex"))...)
	add("transfer-pending", true, rules(there, hold("POST", "transfer")), append(choose, pick("Codex"), press("transfer"))...)
	add("transfer-partial", true, rules(there, answer("POST", "transfer", "transfer.partial")),
		append(choose, pick("Codex"), press("transfer"), shows("Permission denied (os error 13)"))...)
	add("transfer-error", true, rules(there, refuse("POST", "transfer", "failed to read /Users/demo/.claude: "+denied)),
		append(choose, pick("Codex"), press("transfer"), shows("failed to read /Users/demo/.claude: "+denied))...)
	add("transfer-unread", true, rules(refuse("GET", "scope=project", "/Users/demo/demo-app: not a directory")),
		append(choose, shows("/Users/demo/demo-app: not a directory"))...)
}
