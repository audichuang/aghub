package project_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/page/project"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// check opens the multi-select mode with a server and a skill checked, and the
// delete dialog.
func checkTwo(h harness) {
	h.t.Helper()
	h.button(h.tr("multiSelect"))
	h.click("postgres")
	h.click("deploy")
	h.shows("2/4")
	h.button(h.tr("deleteSelected"))
}

const serverDelete = "/mcps/postgres?agents=claude%2Ccodex&confirm=true&" + inProject + "&scope=project"

var serverDeletes = []string{
	"DELETE /agents/claude" + serverDelete,
	"DELETE /agents/codex/mcps/postgres-dev?agents=codex%2Cclaude&confirm=true&" + inProject + "&scope=project",
}

func skillDelete(agents string) string {
	return `DELETE /skills/by-name {"name":"deploy","scopes":[{"scope":"project","project_root":"` + root + `","agents":` + agents + `}],"confirm":true}`
}

func TestBulkDelete(t *testing.T) {
	h := open(t, "", stub.Options{})
	checkTwo(h)
	// codex does not manage the skill, so it is named only when opted in.
	h.shows(h.tr("bulkDeleteMixedConfirm", "count", 2), h.tr("bulkDeleteUnmanagedTitle"), "Codex")
	h.button(h.tr("deleteSelected"))
	h.wrote(append(serverDeletes, skillDelete(`["claude"]`))...)
	h.hides(h.tr("bulkDeleteConfirmTitle"), "2/4")

	h = open(t, "", stub.Options{})
	checkTwo(h)
	h.click(h.tr("deleteSkillIncludeUnmanaged"))
	h.button(h.tr("deleteSelected"))
	h.wrote(append(serverDeletes, skillDelete(`["claude","codex"]`))...)
}

// What was deleted goes from the list and from the address.
func TestBulkDeleteRefreshes(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.click("postgres")
	h.button(h.tr("multiSelect"))
	h.click("deploy")
	h.button(h.tr("deleteSelected"))
	h.net.Set(stub.SubagentsRule{Method: "GET", Path: "all/mcps", Status: 200, Body: "[]"},
		stub.SubagentsRule{Method: "GET", Path: "all/skills", Status: 200, Body: "[]"})
	h.button(h.tr("deleteSelected"))
	h.hides("postgres", "deploy")
	h.shows("code-reviewer")
	if got := h.Env.Router.Query("resource"); got != "" {
		t.Errorf("the address still names %q", got)
	}
}

// Choosing a skill forgets several chosen servers, which the multi-select mode
// would otherwise offer to delete.
func TestChoosingASkillForgetsTheServers(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.click("postgres")
	h.HoldModifiers(ui.Super)
	h.click("公司內部知識庫搜尋（正式環境・含簡體與繁體索引，僅供查詢不可寫入）")
	h.HoldModifiers(0)
	h.click("deploy")
	h.button(h.tr("multiSelect"))
	h.shows("1/4")
}

// Unchecking the last one ends the mode.
func TestUncheckingTheLastEndsMultiSelect(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.button(h.tr("multiSelect"))
	h.click("deploy")
	h.shows("1/4", h.tr("doneSelecting"))
	h.click("deploy")
	h.hides("1/4", "0/4", h.tr("doneSelecting"))
}

func TestBulkDeletePartly(t *testing.T) {
	h := open(t, "", stub.Options{}, stub.SubagentsRule{Method: "DELETE", Path: "agents/codex/", Status: 403, Body: `{"error":"read only"}`})
	checkTwo(h)
	h.button(h.tr("deleteSelected"))
	h.shows(h.tr("bulkDeleteFailedItems", "count", 1, "items", "postgres-dev (codex): read only"),
		h.tr("bulkDeleteConfirmTitle"), "2/4")
}

func TestBulkDeleteWithoutHolders(t *testing.T) {
	h := open(t, "", stub.Options{}, stub.SubagentsRule{Method: "GET", Path: "/holders", Status: 500, Body: `{"error":"cannot ask who holds it"}`})
	checkTwo(h)
	h.shows("cannot ask who holds it")
	if !h.disabled(h.tr("deleteSelected")) {
		t.Error("it can be deleted without knowing who holds it")
	}
	h.button(h.tr("cancel"))
	h.hides("cannot ask who holds it")
	h.wrote()
}

// Leaving the mode forgets the checked ones and shows what the address says.
func TestMultiSelectOff(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.click("postgres")
	h.button(h.tr("multiSelect"))
	h.shows("1/4")
	h.click("deploy")
	h.shows("2/4", "npx -y @modelcontextprotocol/server-postgres")
	h.button(h.tr("doneSelecting"))
	h.hides("2/4")
	h.button(h.tr("multiSelect"))
	h.shows("1/4")
}

func repaired() stub.SubagentsRule {
	return stub.SubagentsRule{Method: "POST", Path: "skills/repair", Status: 200, Body: stub.ProjectFixture("repair.done")}
}

func repair(name string) string {
	if name != "" {
		name = `"name":"` + name + `",`
	}
	return `POST /skills/repair {"scope":"project","project_root":"` + root + `",` + name + `"dry_run":false}`
}

func TestMigration(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.shows(h.tr("skillLayoutOutdatedTitle"), h.tr("skillLayoutOutdatedHint", "count", 3))
	h.button(h.tr("skillLayoutReview"))
	h.shows(h.tr("skillLayoutMigrateExplain"), "release-notes", "diff -r ", h.tr("skillLayoutSummaryBlocked", "count", 1),
		h.tr("skillLayoutApplyN", "count", 2))
	h.net.Set(repaired())
	h.button(h.tr("skillLayoutApplyN", "count", 2))
	// Everything selected is one request.
	h.wrote(repair(""))
	h.shows(h.tr("skillLayoutSummaryDone", "count", 1, "path", root+"/.aghub", "links", 2), h.tr("skillRepairOutcome_done_migrated"))
}

// A finished migration is announced and read again: the banner goes, the account
// stays until the dialog is closed.
func TestMigrationRefreshes(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.button(h.tr("skillLayoutReview"))
	done, left := repaired(), repaired()
	done.Sent = `"dry_run":false`
	left.Body = `{"dry_run":true,"scope":"project","refused":false,"skills":[]}`
	h.net.Set(done, left)
	// Settling would outlast the toast.
	h.press(h.tr("skillLayoutApplyN", "count", 2))
	h.shows(h.tr("skillLayoutMigrated", "count", 1), h.tr("skillRepairOutcome_done_migrated"))
	h.Settle(t)
	h.hides(h.tr("skillLayoutOutdatedTitle"))
	h.button(h.tr("cancel"))
	h.hides(h.tr("skillLayoutMigrateTitle"))
}

// While a run is in flight the ticks stay live and the last account is gone, as
// in React.
func TestMigrationRunningAgain(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.button(h.tr("skillLayoutReview"))
	// A run that did nothing, which leaves everything to run again.
	nothing := repaired()
	nothing.Sent = `"dry_run":false`
	nothing.Body = `{"dry_run":false,"scope":"project","refused":true,"skills":[]}`
	h.net.Set(nothing)
	h.button(h.tr("skillLayoutApplyN", "count", 2))
	h.hides("release-notes")
	h.net.Set(stub.SubagentsRule{Method: "POST", Path: "skills/repair", Sent: `"dry_run":false`, Hold: true})
	// Settling would wait for the held answer. The list is the preview's again.
	h.press(h.tr("skillLayoutRunAgain", "count", 2))
	h.shows("release-notes")
	for _, a := range h.AccessAll() {
		if a.Role == ui.RoleCheckBox && a.Name == longSkill {
			if a.Disabled {
				t.Error("the tick is disabled while running")
			}
			return
		}
	}
	t.Errorf("no tick of %q: %q", longSkill, h.Texts())
}

// Each review starts with everything ticked.
func TestMigrationReviewStartsAfresh(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.button(h.tr("skillLayoutReview"))
	h.control(longSkill, ui.AccessRole(ui.RoleCheckBox))
	h.shows(h.tr("skillLayoutApplyN", "count", 1))
	h.button(h.tr("cancel"))
	h.hides(h.tr("skillLayoutMigrateTitle"))
	h.button(h.tr("skillLayoutReview"))
	h.shows(h.tr("skillLayoutApplyN", "count", 2))
}

func TestMigrationOfSome(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.button(h.tr("skillLayoutReview"))
	h.control(longSkill, ui.AccessRole(ui.RoleCheckBox))
	h.net.Set(repaired())
	h.button(h.tr("skillLayoutApplyN", "count", 1))
	h.wrote(repair("deploy"))
}

func TestMigrationFails(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.button(h.tr("skillLayoutReview"))
	h.net.Set(stub.SubagentsRule{Method: "POST", Path: "skills/repair", Status: 500, Body: `{"error":"disk full"}`})
	// The toast goes before the failing preview stops retrying.
	h.press(h.tr("skillLayoutApplyN", "count", 2))
	h.shows(h.tr("skillLayoutMigrateFailed", "message", "disk full"))
	// The preview fails too: the dialog says so and can read it again. The
	// banner behind it is inert, so the one retry is the dialog's.
	offered := func() int {
		n := 0
		for _, a := range h.AccessAll() {
			if a.Role == ui.RoleButton && a.Name == h.tr("retry") {
				n++
			}
		}
		return n
	}
	if !h.until(func() bool { return offered() == 1 }) {
		t.Fatalf("%d retries offered: %q", offered(), h.Texts())
	}
	h.net.Set()
	h.button(h.tr("retry"))
	h.shows(h.tr("skillLayoutApplyN", "count", 2), "release-notes")
}

func TestMigrationPreviewFails(t *testing.T) {
	h := open(t, "", stub.Options{}, stub.SubagentsRule{Method: "POST", Path: "skills/repair", Status: 500, Body: `{"error":"cannot preview"}`})
	h.shows("cannot preview", "postgres")
	h.net.Set()
	h.button(h.tr("retry"))
	h.hides("cannot preview")
	h.shows(h.tr("skillLayoutOutdatedTitle"))
}

// sidebar opens the dialog the sidebar's "+" opens, over an empty page.
func sidebar(t *testing.T, connection string) (harness, *ui.Signal[bool], *store.Store) {
	t.Helper()
	var opened *ui.Signal[bool]
	var prefs *store.Store
	p := pagetest.Open(t, "/", func(e *page.Env, r *ui.Route) {
		e.Connection = connection
		opened = ui.NewSignal(true)
		project.CreateDialog(e, opened)
	}, stub.Options{}, func(s *store.Store) error { prefs = s; return nil })
	return harness{Page: p, t: t, net: stub.NewSubagentsNet(http.DefaultTransport)}, opened, prefs
}

func pickFolder(t *testing.T, path string, err error) {
	was := project.PickFolder
	project.PickFolder = func() (string, error) { return path, err }
	t.Cleanup(func() { project.PickFolder = was })
}

func stored(t *testing.T, s *store.Store, connection string) []string {
	t.Helper()
	all, err := s.Projects(connection)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range all {
		out = append(out, p.Name+" "+p.Path)
	}
	return out
}

func TestCreateProject(t *testing.T) {
	pickFolder(t, "/Users/demo/工作區/新專案", nil)
	h, opened, prefs := sidebar(t, logic.LocalConnectionID)
	h.button(h.tr("create"))
	h.shows(h.tr("validationProjectPathRequired"), h.tr("validationProjectNameRequired"))
	h.button(h.tr("selectProjectFolder"))
	h.shows("/Users/demo/工作區/新專案")
	h.hides(h.tr("validationProjectPathRequired"), h.tr("validationProjectNameRequired"))
	h.button(h.tr("create"))
	if opened.Peek() {
		t.Error("the dialog stayed")
	}
	if got := stored(t, prefs, logic.LocalConnectionID); !slices.Equal(got, []string{"新專案 /Users/demo/工作區/新專案"}) {
		t.Errorf("stored %q", got)
	}
	// Each opening starts empty.
	opened.Set(true)
	h.Settle(t)
	h.hides("/Users/demo/工作區/新專案")
}

func TestCreateProjectPickerFails(t *testing.T) {
	pickFolder(t, "", errors.New("no permission"))
	h, _, _ := sidebar(t, logic.LocalConnectionID)
	h.button(h.tr("selectProjectFolder"))
	h.shows("no permission")
	h.button(h.tr("cancel"))
}

// Enter sends the form as the button does, and says as much when it cannot.
func TestCreateProjectByEnter(t *testing.T) {
	pickFolder(t, "/Users/demo/工作區/新專案", nil)
	h, opened, prefs := sidebar(t, logic.LocalConnectionID)
	enter := func() {
		h.control(h.tr("projectName"), ui.RoleTextField)
		h.Key(0, ui.KeyEnter)
		h.Settle(t)
	}
	enter()
	h.shows(h.tr("validationProjectPathRequired"), h.tr("validationProjectNameRequired"))
	h.into(h.tr("projectName"), " 自訂名稱 ")
	// A name of one's own is not replaced by the folder's.
	h.button(h.tr("selectProjectFolder"))
	enter()
	if got := stored(t, prefs, logic.LocalConnectionID); !slices.Equal(got, []string{"自訂名稱 /Users/demo/工作區/新專案"}) || opened.Peek() {
		t.Errorf("stored %q, still open: %v", got, opened.Peek())
	}
}

// What cannot be stored is said in the dialog, which keeps what was typed;
// Cancel stores nothing.
func TestCreateProjectNotStored(t *testing.T) {
	h, opened, prefs := sidebar(t, "remote-1")
	h.into(h.tr("projectPath"), "/srv/a")
	h.into(h.tr("projectName"), "Alpha")
	if err := prefs.Set(logic.ProjectsKey("remote-1"), "not a list"); err != nil {
		t.Fatal(err)
	}
	h.button(h.tr("create"))
	h.shows(logic.ProjectsKey("remote-1")+"\"", "/srv/a", "Alpha")
	if err := prefs.Set(logic.ProjectsKey("remote-1"), []any{}); err != nil {
		t.Fatal(err)
	}
	h.button(h.tr("cancel"))
	if got := stored(t, prefs, "remote-1"); len(got) != 0 || opened.Peek() {
		t.Errorf("stored %q, still open: %v", got, opened.Peek())
	}
}

// Leaving a typed remote path names the project after its folder, unless it
// has a name.
func TestRemotePathNamesTheProject(t *testing.T) {
	h, opened, prefs := sidebar(t, "remote-1")
	h.into(h.tr("projectPath"), " /srv/資料平台/ ")
	h.control(h.tr("projectName"), ui.RoleTextField)
	h.into(h.tr("projectPath"), "/srv/other")
	h.control(h.tr("projectName"), ui.RoleTextField)
	h.button(h.tr("create"))
	if got := stored(t, prefs, "remote-1"); !slices.Equal(got, []string{"資料平台 /srv/other"}) || opened.Peek() {
		t.Errorf("stored %q, still open: %v", got, opened.Peek())
	}
}

// One folder picker at a time, and its answer is for the dialog that asked.
func TestFolderPickedTooLate(t *testing.T) {
	was := project.PickFolder
	asked, answer := make(chan bool, 2), make(chan string)
	project.PickFolder = func() (string, error) { asked <- true; return <-answer, nil }
	t.Cleanup(func() { project.PickFolder = was })
	h, opened, _ := sidebar(t, logic.LocalConnectionID)
	h.button(h.tr("selectProjectFolder"))
	h.button(h.tr("selectProjectFolder"))
	if len(asked) != 1 {
		t.Errorf("%d folder pickers opened", len(asked))
	}
	h.button(h.tr("cancel"))
	opened.Set(true)
	h.Settle(t)
	answer <- "/Users/demo/late"
	h.Settle(t)
	h.shows(h.tr("clickToBrowse"))
	h.hides("/Users/demo/late", "late")
}

func TestRemotePickerCancel(t *testing.T) {
	was := project.ListRemoteDirectories
	t.Cleanup(func() { project.ListRemoteDirectories = was })
	project.ListRemoteDirectories = func(_ context.Context, _ logic.Connection, path string) (project.DirectoryListing, error) {
		return project.DirectoryListing{Path: path}, nil
	}
	h, opened, _ := sidebar(t, "remote-1")
	h.into(h.tr("projectPath"), "/srv/a")
	h.button(h.tr("browseRemoteDirectory"))
	h.into(h.tr("projectPath"), "/srv/b")
	h.button(h.tr("cancel"))
	h.hides(h.tr("remoteDirectoryPickerTitle"), "/srv/b")
	h.shows("/srv/a")
	if !opened.Peek() {
		t.Error("the project dialog closed too")
	}
}

func TestCreateRemoteProject(t *testing.T) {
	was := project.ListRemoteDirectories
	t.Cleanup(func() { project.ListRemoteDirectories = was })
	var asked []string
	failing, extra := false, ""
	project.ListRemoteDirectories = func(_ context.Context, _ logic.Connection, path string) (project.DirectoryListing, error) {
		asked = append(asked, path)
		if failing {
			return project.DirectoryListing{}, errors.New("ssh: connection refused")
		}
		if path == "~" {
			entries := []project.DirectoryEntry{{Name: "..", Path: "/home"}, {Name: "work", Path: "/home/demo/work"}}
			if extra != "" {
				entries = append(entries, project.DirectoryEntry{Name: extra, Path: "/home/demo/" + extra})
			}
			return project.DirectoryListing{Path: "/home/demo", Entries: entries}, nil
		}
		return project.DirectoryListing{Path: path}, nil
	}
	h, opened, prefs := sidebar(t, "remote-1")
	h.button(h.tr("browseRemoteDirectory"))
	h.shows(h.tr("remoteDirectoryPickerTitle"), h.tr("parentDirectory"), "work")
	h.click("work")
	h.shows(h.tr("remoteDirectoryEmpty"))
	h.button(h.tr("selectCurrentDirectory"))
	h.hides(h.tr("remoteDirectoryPickerTitle"))
	h.button(h.tr("create"))
	if got := stored(t, prefs, "remote-1"); !slices.Equal(got, []string{"work /home/demo/work"}) || opened.Peek() {
		t.Errorf("stored %q", got)
	}
	if !slices.Equal(asked, []string{"~", "/home/demo/work"}) {
		t.Errorf("asked %q", asked)
	}

	// A typed path is read by the button and by Enter, a blank one is the home.
	asked = nil
	h, opened, prefs = sidebar(t, "remote-3")
	h.button(h.tr("browseRemoteDirectory"))
	h.into(h.tr("projectPath"), "/srv/甲")
	h.button(h.tr("goToPath"))
	h.shows(h.tr("remoteDirectoryEmpty"))
	h.into(h.tr("projectPath"), " /srv/乙 ")
	h.Key(0, ui.KeyEnter)
	h.Settle(t)
	h.into(h.tr("projectPath"), " ")
	h.button(h.tr("goToPath"))
	h.shows("work")
	if want := []string{"~", "/srv/甲", "/srv/乙", "~"}; !slices.Equal(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
	// Refreshing reads the same directory again and shows what it now has.
	asked, extra = nil, "new-folder"
	h.button(h.tr("refreshRemoteDirectories"))
	h.shows("new-folder")
	if !slices.Equal(asked, []string{"~"}) {
		t.Errorf("a refresh asked %q", asked)
	}
	// One that fails says why, keeps what was read, and can be asked again.
	failing = true
	h.button(h.tr("refreshRemoteDirectories"))
	h.shows("ssh: connection refused", "new-folder")
	failing = false
	h.button(h.tr("refreshRemoteDirectories"))
	if h.has("ssh: connection refused") {
		t.Error("the reason stayed")
	}
	h.into(h.tr("projectPath"), "/srv/乙")
	h.Key(0, ui.KeyEnter)
	h.Settle(t)
	h.button(h.tr("selectCurrentDirectory"))
	h.button(h.tr("create"))
	if got := stored(t, prefs, "remote-3"); !slices.Equal(got, []string{"乙 /srv/乙"}) || opened.Peek() {
		t.Errorf("stored %q", got)
	}

	// A path never read has nothing to fall back on.
	failing = true
	h, _, _ = sidebar(t, "remote-2")
	h.button(h.tr("browseRemoteDirectory"))
	h.shows(h.tr("remoteDirectoryLoadFailed"), "ssh: connection refused")
	if !h.disabled(h.tr("selectCurrentDirectory")) {
		t.Error("a directory that was not read can be chosen")
	}
}
