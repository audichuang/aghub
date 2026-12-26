package app

// The destructive and the failing paths of the dialogs that write.

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// tick presses the last checkbox named label: the dialog's, over the page.
func (a actions) tick(label string) {
	a.t.Helper()
	var at *ui.Rect
	for _, n := range a.AccessAll() {
		if n.Role == ui.RoleCheckBox && n.Name == label && !n.Disabled {
			at = &n.Bounds
		}
	}
	if at == nil {
		a.t.Fatalf("no checkbox %q; shown %q", label, a.Texts())
	}
	a.ClickAt(at.Center())
	a.settle()
}

// choose picks option in the select box named label.
func (a actions) choose(label, option string) {
	a.t.Helper()
	at, ok := a.AccessByRole(ui.RolePopUpButton, label)
	if !ok {
		a.t.Fatalf("no select %q; shown %q", label, a.Texts())
	}
	a.ClickAt(at.Bounds.Center())
	a.settle()
	a.press(option)
}

func (a actions) wroteNothing(when string) {
	a.t.Helper()
	if w := a.writes(); len(w) != 0 {
		a.t.Fatalf("%s: wrote %q", when, w)
	}
}

func TestBulkManageRemovesOnlyOnceConfirmed(t *testing.T) {
	a := openActions(t, nil)
	a.quiet()
	a.press(zh.T("bulkManageGroupAgents"))
	a.tick("Claude Code")
	a.button(zh.T("bulkAgentsApply"))
	a.sees(zh.T("bulkAgentsConfirmRemoveTitle"), zh.T("bulkAgentsConfirmRemoveBody", "count", 3))
	a.wroteNothing("before the confirmation")

	a.button(zh.T("cancel"))
	if a.HasText(zh.T("bulkAgentsConfirmRemoveTitle")) {
		t.Fatal("the confirmation is still up")
	}
	a.wroteNothing("after backing out")

	a.button(zh.T("bulkAgentsApply"))
	a.sees(zh.T("bulkAgentsConfirmRemoveTitle"))
	// What the page reads back once claude is gone.
	a.net.Set(answer("GET", "agents/all/skills", `[{"name":"pdf","source":"global","agent":"codex","source_path":"/Users/demo/.codex/skills/pdf/SKILL.md","enabled":true,"tools":[]}]`))
	a.button(zh.T("bulkAgentsApply"))
	for _, name := range []string{"pdf", "docx", "skill-creator"} {
		a.wrote("POST /skills/reconcile", `"name":"`+name+`"`, `"added":null`, `"removed":["claude"]`, `"scope":"global"`, `"confirm":true`)
	}
	a.sees(zh.T("bulkAgentsDone", "count", 3))
	if n := a.count("POST /skills/reconcile"); n != 3 {
		t.Errorf("%d writes, want one a skill", n)
	}
	a.until("the list read again", func() bool { return len(a.list.Names()) == 1 })
}

func TestBulkManageSaysWhatFailed(t *testing.T) {
	for _, c := range []struct{ name, body string }{
		{"refused", ""},
		{"in part", `{"success_count":0,"failed_count":1,"results":[{"agent":"claude","scope":"global","project_root":null,"action":"remove","success":false,"ok":false,"already_present":false,"error":"boom"}]}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			rule := refuse("POST", "skills/reconcile", "boom")
			if c.body != "" {
				rule = answer("POST", "skills/reconcile", c.body)
			}
			a := openActions(t, nil, rule)
			a.quiet()
			a.press(zh.T("bulkManageGroupAgents"))
			a.tick("Claude Code")
			a.button(zh.T("bulkAgentsApply"))
			a.button(zh.T("bulkAgentsApply"))
			a.sees(zh.T("bulkAgentsSomeFailed", "success", 0, "failed", 3), "boom")
		})
	}
}

// Agents that read one directory go together, as removing one takes it from both.
const sharedCoverage = `[
	{"id":"claude","scope":"global","needs_link":true,"supported":true,"shared_with":["codex"]},
	{"id":"codex","scope":"global","needs_link":true,"supported":true,"shared_with":["claude"]}
]`

func TestBulkManageSharedAgentsGoTogether(t *testing.T) {
	a := openActions(t, nil, answer("GET", "skills/coverage", sharedCoverage))
	a.quiet()
	a.press(zh.T("bulkManageGroupAgents"))
	a.sees(zh.T("sourceSharedAgentGroup"))
	a.tick("Claude Code")
	a.button(zh.T("bulkAgentsApply"))
	a.button(zh.T("bulkAgentsApply"))
	a.wrote("POST /skills/reconcile", `"name":"pdf"`, `"removed":["claude","codex"]`)
}

func TestManageAgentsRefused(t *testing.T) {
	a := openActions(t, nil, refuse("POST", "skills/reconcile", "boom"))
	a.press(zh.T("manageAgents"))
	a.press("Codex")
	a.button(zh.T("applyChanges"))
	a.button(zh.T("applyChanges"))
	// The dialog stays, its row marked and the choice still made.
	a.sees("boom", zh.T("unknownError"))
	a.net.Set()
	a.button(zh.T("applyChanges"))
	a.button(zh.T("applyChanges"))
	a.sees(zh.T("agentChangesApplied", "count", 1))
}

func TestManageAgentsKeepsTheLastCopy(t *testing.T) {
	a := openActions(t, nil)
	a.quiet()
	// Only Claude Code has it, so moving it to Codex leaves nothing to copy.
	a.press("docx")
	a.press(zh.T("manageAgents"))
	a.tick("Claude Code")
	a.tick("Codex")
	a.button(zh.T("applyChanges"))
	a.sees(zh.T("manageAgentsAddThenRemove"))
	a.wroteNothing("with the only copy going away")
}

// Codex has a copy aghub did not put there.
const unmanagedHolder = `{"managed":["claude"],"unmanaged":["codex"],"all":["claude","codex"]}`

func TestDeleteLeavesUnmanagedUnlessTicked(t *testing.T) {
	for _, include := range []bool{false, true} {
		a := openActions(t, nil, answer("GET", "/holders", unmanagedHolder))
		a.press(zh.T("deleteSkill"))
		a.sees(zh.T("deleteSkillUnmanagedHint"))
		agents := `"agents":["claude"]`
		if include {
			a.tick(zh.T("deleteSkillIncludeUnmanaged"))
			agents = `"agents":["claude","codex"]`
		}
		a.button(zh.T("deleteAll"))
		a.wrote("DELETE /skills/by-name", `"name":"pdf"`, agents)
	}
}

func TestBulkDeleteLeavesUnmanagedUnlessTicked(t *testing.T) {
	for _, include := range []bool{false, true} {
		a := openActions(t, nil, answer("GET", "/holders", unmanagedHolder))
		a.quiet()
		a.press(zh.T("multiSelect"))
		a.button(zh.T("deleteSelected"))
		a.sees(zh.T("bulkDeleteUnmanagedHint"))
		agents := `"agents":["claude"]`
		if include {
			a.tick(zh.T("deleteSkillIncludeUnmanaged"))
			agents = `"agents":["claude","codex"]`
		}
		a.button(zh.T("deleteSelected"))
		a.wrote("DELETE /skills/by-name", `"name":"pdf"`, agents)
	}
}

func TestBulkDeleteHoldersFail(t *testing.T) {
	a := openActions(t, nil, refuse("GET", "/holders", "no holders"))
	a.quiet()
	a.press(zh.T("multiSelect"))
	a.button(zh.T("deleteSelected"))
	a.sees("no holders")
	a.wroteNothing("without knowing the holders")
	a.net.Set()
	a.button(zh.T("retry"))
	a.sees(zh.T("bulkDeleteSkillConfirm", "count", 1))
}

func TestWithheldFails(t *testing.T) {
	a := openActions(t, nil,
		ok("GET", "skills/withheld", "withheld"),
		refuse("POST", "skills/import", "link refused"),
		refuse("DELETE", "skills/old-report", "still in use"),
	)
	a.quiet()
	a.press(zh.T("withheldSkillsReview"))
	a.press("old-report Claude Code")
	a.button(zh.T("withheldSkillsGrant"))
	a.sees(zh.T("withheldSkillsGrantFailed", "name", "old-report"), "claude: link refused")
	a.press(zh.T("delete"))
	a.button(zh.T("withheldSkillsConfirmDelete"))
	a.sees(zh.T("withheldSkillsDeleteFailed", "name", "old-report"), "still in use")
}

func TestTransferRefused(t *testing.T) {
	a := openActions(t, func(m *Model) {
		if _, err := m.env.Store.AddProject(m.env.Connection, "示範專案", "/Users/demo/project"); err != nil {
			t.Fatal(err)
		}
	}, answer("GET", "project_root=%2FUsers%2Fdemo%2Fproject", "[]"), refuse("POST", "skills/transfer", "boom"))
	a.press(zh.T("transfer"))
	a.press(zh.T("selectScopePlaceholder"))
	a.press("示範專案")
	a.press("Codex")
	a.button(zh.T("transfer"))
	a.wrote("POST /skills/transfer", `"agent":"codex"`)
	a.sees("boom", zh.T("selectAgentsForCopy", "destination", "示範專案"))
}

func TestSyncPrivateRepository(t *testing.T) {
	a := openActions(t, nil, ok("GET", "/credentials", "credentials"))
	a.quiet()
	a.press(zh.T("syncFromSource"))
	a.tick(zh.T("privateRepo"))
	a.choose(zh.T("selectCredential"), "個人用權杖")
	a.button(zh.T("scanRepo"))
	a.wrote("POST /skills/git/scan", `"credential_id":"cred-personal"`)
	// Another branch is read in the session of the first scan.
	a.sees(zh.T("branch"))
	a.choose(zh.T("branch"), "next")
	a.wrote("POST /skills/git/scan", `"branch":"next"`, `"session_id":"scan-1"`, `"credential_id":"cred-personal"`)
}

func TestCancelWritesNothing(t *testing.T) {
	for _, open := range []string{"deleteSkill", "manageTags", "manageAgents", "syncFromSource", "bulkManageGroupAgents"} {
		t.Run(open, func(t *testing.T) {
			a := openActions(t, nil)
			a.quiet()
			before := strings.Join(a.Texts(), "\n")
			a.press(zh.T(open))
			if strings.Join(a.Texts(), "\n") == before {
				t.Fatal("nothing opened")
			}
			dismiss := "cancel"
			if open == "manageTags" {
				dismiss = "menu.close"
			}
			a.button(zh.T(dismiss))
			// The button lay over a badge of the page, which now shows its hint.
			a.MoveTo(ui.Point{X: 1, Y: 1})
			a.settle()
			if now := strings.Join(a.Texts(), "\n"); now != before {
				t.Errorf("shows %q, before %q", now, before)
			}
			a.wroteNothing("on cancel")
		})
	}
}
