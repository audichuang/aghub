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
