package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func ok(method, path, fixture string) stub.SubagentsRule {
	return stub.SubagentsRule{Method: method, Path: path, Status: 200, Body: stub.SkillsFixture(fixture)}
}

func refuse(method, path, why string) stub.SubagentsRule {
	return stub.SubagentsRule{Method: method, Path: path, Status: 400, Body: `{"error":"` + why + `","code":"INTERNAL"}`}
}

func answer(method, path, body string) stub.SubagentsRule {
	return stub.SubagentsRule{Method: method, Path: path, Status: 200, Body: body}
}

// fill types into the text field named label; Focus would take the label's text.
func (a actions) fill(label, text string) {
	a.t.Helper()
	at, ok := a.AccessByRole(ui.RoleTextField, label)
	if !ok {
		a.t.Fatalf("no field %q; shown %q", label, a.Texts())
	}
	a.ClickAt(at.Bounds.Center())
	a.Type(text)
	a.settle()
}

// quiet lets the toasts of the first load go, so a press cannot land on one.
func (a actions) quiet() { a.Advance(time.Minute) }

func (a actions) count(part string) (n int) {
	for _, w := range a.writes() {
		if strings.Contains(w, part) {
			n++
		}
	}
	return n
}

// The commit the check judged goes along: the server installs that one or none.
func TestApplyUpdate(t *testing.T) {
	a := openActions(t, nil, ok("GET", "skills/check-updates", "check-updates-judged"))
	a.button(zh.T("apply"))
	a.wrote("POST /skills/apply-update ", `"name":"pdf"`, `"scope":"global"`, `"confirm":true`, `"judgedCommit":"288800e4b040c86e80082810c04ca488006c7040"`)
	a.sees(zh.T("skillSyncedSuccessfully"))
}

// A skill the last check did not answer for has a button that checks again.
func TestCheckForUpdates(t *testing.T) {
	a := openActions(t, nil, answer("GET", "skills/check-updates", `{"results":[]}`))
	a.quiet()
	a.net.Set(refuse("GET", "skills/check-updates", "offline"))
	a.button(zh.T("checkForSkillUpdates"))
	a.sees(zh.T("skillUpdateCheckError"), "offline")
	a.quiet()
	a.net.Set()
	a.button(zh.T("checkForSkillUpdates"))
	a.sees(zh.T("apply"))
}

func TestLocationsShowMore(t *testing.T) {
	var installs []string
	for _, dir := range []string{"a", "b", "c", "d"} {
		installs = append(installs, `{"name":"pdf","source":"global","agent":"claude","source_path":"/Users/demo/`+dir+`/pdf/SKILL.md","enabled":true,"tools":[]}`)
	}
	a := openActions(t, nil, answer("GET", "agents/all/skills", "["+strings.Join(installs, ",")+"]"))
	a.quiet()
	const last = "/Users/demo/d/pdf"
	if a.HasText(last) {
		t.Fatal("all four locations show at first")
	}
	a.press(zh.T("showMore", "count", 2))
	a.sees(last)
	a.press(zh.T("showLess"))
	if a.HasText(last) {
		t.Error("the fourth location still shows")
	}
}

func TestApplyUpdateRefused(t *testing.T) {
	a := openActions(t, nil, ok("POST", "skills/apply-update", "apply-update-refused"))
	a.button(zh.T("apply"))
	a.sees("上游已經移動到另一個 commit")
}

func TestUpdateAllPartly(t *testing.T) {
	a := openActions(t, nil, ok("GET", "skills/check-updates", "check-updates-judged"))
	a.button(zh.T("sourceUpdateAll"))
	a.wrote("POST /skills/apply-updates", `"source":"https://github.com/anthropics/skills.git"`, `"names":["docx","pdf"]`, `"confirm":true`,
		`"judgedCommits":{"docx":"5b1f0c22b040c86e80082810c04ca488006c7040","pdf":"288800e4b040c86e80082810c04ca488006c7040"}`)
	a.sees(zh.T("sourceUpdateSomeFailedOne", "count", 1), "docx: 本機有未儲存的修改")
}

func TestRefreshSaysWhatItFound(t *testing.T) {
	a := openActions(t, nil)
	a.quiet()
	a.press(zh.T("refreshSkills"))
	a.sees(zh.T("skillCheckCompleteWithUpdates", "count", 1))

	a.quiet()
	a.net.Set(refuse("GET", "skills/check-updates", "offline"))
	a.press(zh.T("refreshSkills"))
	a.sees(zh.T("skillUpdateCheckError"), "offline")
}

func TestBulkDelete(t *testing.T) {
	a := openActions(t, nil)
	a.quiet()
	a.press(zh.T("multiSelect"))
	a.press("docx")
	a.sees("2/10")
	a.button(zh.T("deleteSelected"))
	a.sees(zh.T("bulkDeleteSkillConfirm", "count", 2))
	a.button(zh.T("deleteSelected"))
	a.wrote("DELETE /skills/by-name", `"name":"pdf"`)
	a.wrote("DELETE /skills/by-name", `"name":"docx"`)
	a.until("the end of the selection", func() bool { return !a.HasText("2/10") })
}

func TestBulkDeleteFailureKeepsTheSelection(t *testing.T) {
	a := openActions(t, nil, refuse("DELETE", "skills/by-name", "boom"))
	a.quiet()
	a.press(zh.T("multiSelect"))
	a.button(zh.T("deleteSelected"))
	a.button(zh.T("deleteSelected"))
	a.sees("boom", "1/10", zh.T("bulkDeleteSkillConfirm", "count", 1))
}

func TestBulkTags(t *testing.T) {
	a := openActions(t, nil)
	a.quiet()
	a.press(zh.T("multiSelect"))
	a.press("docx")
	// The floating bar's, ahead of the detail's button of the same name.
	a.press(zh.T("manageTags"))
	if err := a.Focus(zh.T("addTag")); err != nil {
		t.Fatal(err)
	}
	a.Type("文件")
	a.Key(0, ui.KeyEnter)
	a.settle()
	tags, err := a.env.Store.SkillTags()
	if err != nil || len(tags["pdf"]) != 1 || len(tags["docx"]) != 1 {
		t.Errorf("tags %v %v", tags, err)
	}
}

func TestTagFilter(t *testing.T) {
	a := openActions(t, func(m *Model) {
		if err := m.env.Store.SetSkillTags(logic.SkillTags{"docx": {"文件", "office", "third"}}); err != nil {
			t.Fatal(err)
		}
	})
	// Two chips and a count on the row, and every tag over the list.
	a.sees("+1", "third", zh.T("untagged"))
	a.press("third")
	if names := a.list.Names(); len(names) != 1 || names[0] != "docx" {
		t.Errorf("the list shows %v", names)
	}
}

func TestBulkManageGroupAgents(t *testing.T) {
	a := openActions(t, nil)
	a.quiet()
	a.press(zh.T("bulkManageGroupAgents"))
	a.sees(zh.T("bulkManageGroupAgents"))
	// Codex has two of the three: ticking it adds the third.
	a.press("Codex")
	a.button(zh.T("bulkAgentsApply"))
	a.wrote("POST /skills/reconcile", `"added":["codex"]`, `"name":"docx"`, `"confirm":true`)
}

func TestAddMenuOpensItsPanels(t *testing.T) {
	a := openActions(t, nil)
	a.quiet()
	for menu, title := range map[string]string{
		"createCustomSkill":  "createCustomSkill",
		"importFromFile":     "importFromFile",
		"importRemoteSource": "importFromGitRepository",
	} {
		a.press(zh.T("addSkill"))
		a.press(zh.T(menu))
		a.sees(zh.T(title))
		a.press("docx")
		if a.HasText(zh.T(title)) {
			t.Errorf("choosing a skill left the %s panel up", menu)
		}
	}
}

func TestViewSourceAndImportFromIt(t *testing.T) {
	a := openActions(t, nil)
	a.quiet()
	a.press("docx")
	a.press(zh.T("viewSkillSource"))
	a.sees(zh.T("scopeGlobal"), zh.T("importFromThisSource"))
	if got := a.Location(); !strings.HasPrefix(got, "/skills?source=") {
		t.Errorf("at %s", got)
	}
	a.press(zh.T("importFromThisSource"))
	a.sees(zh.T("importFromGitRepository"))
	// Another skill takes the panel back, and the source opens on its list again.
	a.press("docx")
	a.press(zh.T("viewSkillSource"))
	a.sees(zh.T("importFromThisSource"))
}

// What fills the panel is the page's own: leaving gives it up, however the page
// is come back to.
func TestLeavingClosesThePanel(t *testing.T) {
	a := openActions(t, nil)
	a.quiet()
	a.press("docx")
	a.press(zh.T("viewSkillSource"))
	a.press(zh.T("importFromThisSource"))
	a.sees(zh.T("importFromGitRepository"))
	leave := func(back string) {
		a.env.Go("/mcp")
		a.settle()
		a.env.Go(back)
		a.settle()
	}
	leave("/skills?source=anthropics%2Fskills")
	a.sees(zh.T("importFromThisSource"))

	a.press(zh.T("addSkill"))
	a.press(zh.T("createCustomSkill"))
	leave("/skills")
	a.sees(zh.T("deleteSkill"))
}

// The recordings together carry an import to its end, in either scope: every
// agent that can take the skill is picked, and what was scanned is installed.
func TestImportFromARepository(t *testing.T) {
	for scope, at := range map[string]string{
		"global":  "/skills",
		"project": "/skills?scope=project%3A%2FUsers%2Fdemo%2Fdemo-app",
	} {
		t.Run(scope, func(t *testing.T) {
			a := openActions(t, func(m *Model) {
				if _, err := m.env.Store.AddProject(m.env.Connection, "demo-app", "/Users/demo/demo-app"); err != nil {
					t.Fatal(err)
				}
			})
			a.env.Go(at)
			a.settle()
			a.quiet()
			a.press(zh.T("addSkill"))
			a.press(zh.T("importRemoteSource"))
			a.fill(zh.T("githubRepoUrl"), "https://github.com/anthropics/skills")
			a.press(zh.T("scanRepo"))
			a.sees("Word documents.")
			a.Wheel(ui.Point{X: 900, Y: 500}, 0, 2000, true, 0) // the button is below the fold
			a.Advance(time.Second)
			a.press(zh.T("installSelected"))
			a.wrote("POST /skills/git/install", `"agents":["claude","codex","gemini","opencode","pi","acme-internal"]`, `"skill_paths":["skills/pdf","skills/docx"]`, `"scope":"`+scope+`"`)
			a.sees("docx", zh.T("importAnother"))
		})
	}
}

func TestViewUnknownSource(t *testing.T) {
	a := openActions(t, nil)
	a.env.Go("/skills?source=nobody/nothing")
	a.settle()
	a.sees(zh.T("sourceNotInCurrentScope"))
}

func TestStarSkill(t *testing.T) {
	a := openActions(t, nil)
	a.quiet()
	check := func(want []string, label, first string) {
		t.Helper()
		if got, err := a.env.Store.StarredSkills(); err != nil || !slices.Equal(got, want) {
			t.Errorf("starred %q %v, want %q", got, err, want)
		}
		if _, ok := a.AccessByRole(ui.RoleButton, label); !ok {
			t.Errorf("no button %q", label)
		}
		if names := a.list.Names(); names[0] != first {
			t.Errorf("the list shows %v, want %s first", names, first)
		}
	}
	a.press(zh.T("starSkill"))
	check([]string{"pdf"}, zh.T("unstarSkill"), "pdf")
	a.press(zh.T("unstarSkill"))
	check(nil, zh.T("starSkill"), "docx")
}

func TestStarSkillFails(t *testing.T) {
	a := openActions(t, func(m *Model) {
		if err := m.env.Store.Set("starredSkills", 7); err != nil {
			t.Fatal(err)
		}
	})
	a.quiet()
	a.press(zh.T("starSkill"))
	a.sees(zh.T("favoriteSaveError"))
}

func TestSearchOnSkillsSh(t *testing.T) {
	a := openActions(t, nil)
	a.press(zh.T("searchOnSkillsSh"))
	if got := a.Location(); got != "/skills-sh/search?q=pdf" {
		t.Errorf("at %s", got)
	}
}

// needsCredential is a check that could not read pdf's source.
const needsCredential = `{"results":[{"name":"pdf","scope":"global","status":"uncheckable","reason":"auth"}]}`

func TestBindCredential(t *testing.T) {
	a := openActions(t, nil,
		answer("GET", "skills/check-updates", needsCredential),
		answer("GET", "credentials/source-bindings", `[]`),
		ok("GET", "/credentials", "credentials"),
		answer("PUT", "credentials/source-bindings", `{"source":"x","credentialId":"cred-work","credentialName":"github.com"}`),
	)
	// The row's badge.
	a.press(zh.T("skillNeedsCredential"))
	// The credential named after the source's host is the one offered.
	a.sees(zh.T("bindCredentialToSource"), "github.com")
	a.button(zh.T("bind"))
	a.wrote("PUT /credentials/source-bindings", `"source":"https://github.com/anthropics/skills.git"`, `"credentialId":"cred-work"`)
	a.sees(zh.T("sourceCredentialBound"))
}

func TestCreateCredentialAndBind(t *testing.T) {
	a := openActions(t, nil,
		answer("GET", "skills/check-updates", needsCredential),
		answer("GET", "credentials/source-bindings", `[]`),
		answer("GET", "/credentials", `[]`),
		answer("PUT", "credentials/source-bindings", `{"source":"x","credentialId":"cred-new","credentialName":"github.com"}`),
		ok("POST", "/credentials", "credential-created"),
	)
	// The row's badge.
	a.press(zh.T("skillNeedsCredential"))
	a.sees(zh.T("noCredentialsAvailable"))
	a.button(zh.T("createCredentialAndBind"))
	a.button(zh.T("create"))
	a.sees(zh.T("validationCredentialTokenRequired"))
	if w := a.writes(); len(w) != 0 {
		t.Fatalf("wrote without a token: %q", w)
	}
	a.fill(zh.T("credentialToken"), "ghp_example")
	a.button(zh.T("create"))
	a.wrote("POST /credentials ", `"name":"github.com"`, `"token":"ghp_example"`)
	a.wrote("PUT /credentials/source-bindings", `"credentialId":"cred-new"`)
}

func TestSyncFromSource(t *testing.T) {
	a := openActions(t, nil)
	a.quiet()
	a.press(zh.T("syncFromSource"))
	a.button(zh.T("scanRepo"))
	a.wrote("POST /skills/git/scan", `"url":"https://github.com/anthropics/skills.git"`)
	a.sees(strings.ToUpper(zh.T("skillFoundInRepo")), "v2.1.0")
	a.button(zh.T("confirm"))
	a.wrote("POST /skills/git/sync", `"session_id":"scan-1"`, `"skill_path":"skills/pdf"`, `"/Users/demo/.claude/skills/pdf/SKILL.md"`)
	a.sees(zh.T("skillSyncedSuccessfully"))
}

// A sync the server says it did not do is not a success.
func TestSyncRefused(t *testing.T) {
	a := openActions(t, nil, answer("POST", "skills/git/sync", `{"success":false,"name":null,"updated_hash":null,"error":"local edits"}`))
	a.quiet()
	a.press(zh.T("syncFromSource"))
	a.button(zh.T("scanRepo"))
	a.button(zh.T("confirm"))
	a.sees("local edits", zh.T("syncSkill"))
	if a.HasText(zh.T("skillSyncedSuccessfully")) {
		t.Error("reported as synced")
	}
}

func TestSyncScanFails(t *testing.T) {
	a := openActions(t, nil, refuse("POST", "skills/git/scan", "no such repository"))
	a.quiet()
	a.press(zh.T("syncFromSource"))
	a.button(zh.T("scanRepo"))
	a.sees("no such repository", zh.T("scanRepo"))
}

func TestOpenInEditor(t *testing.T) {
	a := openActions(t, nil,
		ok("GET", "integrations/code-editors", "code-editors"),
		refuse("POST", "integrations/open-with-editor", "editor is gone"),
	)
	a.quiet()
	a.press(zh.T("editInEditor"))
	a.wrote("POST /integrations/open-with-editor", `"editor":"vs_code"`, "/Users/demo/.claude/skills/pdf/SKILL.md")
	a.sees("editor is gone")
}

func TestMigrate(t *testing.T) {
	preview := ok("POST", "skills/repair", "repair-preview")
	a := openActions(t, nil, preview)
	a.quiet()
	a.sees(zh.T("skillLayoutOutdatedRowHint", "count", 4))
	a.press(zh.T("skillLayoutPreviewMigration"))
	a.sees(zh.T("skillLayoutMigrateTitle"), "aghub-cli repair my-notes")
	// Unticking one sends the others by name.
	a.press("docx")
	a.sees(zh.T("skillLayoutApplyN", "count", 2))
	a.button(zh.T("skillLayoutApplyN", "count", 2))
	a.wrote("POST /skills/repair", `"name":"pdf"`, `"dry_run":false`)
	a.wrote("POST /skills/repair", `"name":"dataviz"`, `"dry_run":false`)
	if a.count(`"name":"docx","dry_run":false`) != 0 {
		t.Error("the unticked skill was sent")
	}
}

func TestMigrateFails(t *testing.T) {
	a := openActions(t, nil, ok("POST", "skills/repair", "repair-preview"))
	a.quiet()
	a.press(zh.T("skillLayoutPreviewMigration"))
	a.net.Set(refuse("POST", "skills/repair", "disk full"))
	a.button(zh.T("skillLayoutApplyN", "count", 3))
	a.sees("disk full")
}

func TestWithheld(t *testing.T) {
	a := openActions(t, nil, ok("GET", "skills/withheld", "withheld"))
	a.quiet()
	a.sees(zh.T("withheldSkillsRow", "count", 2))
	a.press(zh.T("withheldSkillsReview"))
	a.press("old-report Claude Code")
	a.button(zh.T("withheldSkillsGrant"))
	a.wrote("POST /agents/claude/skills/import", `"path":"/Users/demo/.aghub/old-report/SKILL.md"`)
	a.sees(zh.T("withheldSkillsGranted", "name", "old-report", "count", 1))
	a.quiet()
	a.press(zh.T("delete"))
	a.button(zh.T("withheldSkillsConfirmDelete"))
	a.wrote("DELETE /agents/claude/skills/old-report")
}

func TestBackgroundCheckNews(t *testing.T) {
	file := filepath.Join(t.TempDir(), "skill-check-last.json")
	// Later than any check this test makes.
	if err := os.WriteFile(file, []byte(`{"finishedAt":"2100-01-01T00:00:00Z","updateAvailable":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// The app's own count of pending updates speaks for itself.
	with := openActions(t, func(m *Model) { m.lastCheckFile = file })
	if with.HasText(zh.T("backgroundCheckFoundUpdates", "count", 3)) {
		t.Error("said beside the pending updates")
	}
	a := openActions(t, func(m *Model) { m.lastCheckFile = file }, answer("GET", "skills/check-updates", `{"results":[]}`))
	a.sees(zh.T("backgroundCheckFoundUpdates", "count", 3))
}

func TestLastCheckPath(t *testing.T) {
	home := func() (string, error) { return "/h", nil }
	none := func() (string, error) { return "", errors.New("no home") }
	env := func(set map[string]string) func(string) string { return func(k string) string { return set[k] } }
	for _, c := range []struct {
		goos string
		env  map[string]string
		home func() (string, error)
		want string
	}{
		{"darwin", nil, home, "/h/Library/Application Support/aghub"},
		{"linux", nil, home, "/h/.local/share/aghub"},
		{"linux", map[string]string{"XDG_DATA_HOME": "/x"}, home, "/x/aghub"},
		{"windows", map[string]string{"APPDATA": "/roaming"}, home, "/roaming/aghub"},
		{"linux", map[string]string{"AGHUB_DATA_DIR": "/d"}, home, "/d"},
		{"linux", nil, none, ""},
	} {
		want := ""
		if c.want != "" {
			want = filepath.Join(c.want, "skill-check-last.json")
		}
		if got := logic.LastCheckPath(c.goos, env(c.env), c.home); got != want {
			t.Errorf("%s %v: %q, want %q", c.goos, c.env, got, want)
		}
	}
}
