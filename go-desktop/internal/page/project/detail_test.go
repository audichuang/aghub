package project_test

import (
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// A chosen skill shows the skills page's detail, in the project's scope.
func TestProjectSkillDetail(t *testing.T) {
	h := open(t, "?type=skill&resource=deploy", stub.Options{})
	// Its record in the project's lock, and what writes go to.
	h.shows(h.tr("manageAgents"), h.tr("installedFrom"), "acme/project-skills")
	// Usage is the user's own: no chip of it in a project.
	h.hides(h.tr("skillUsageNever"))
	h.button(h.tr("viewSkillSource"))
	want := "/skills?scope=project%3A%2FUsers%2Fdemo%2Fdemo-app&source=acme%2Fproject-skills"
	if got := h.Env.Router.Location(); got != want {
		t.Errorf("at %s, want %s", got, want)
	}
}

// Coming back, the cached resources show the detail at once; its dialogs must
// be the page's own.
func TestProjectSkillDeleteAfterComingBack(t *testing.T) {
	const at = "?type=skill&resource=deploy"
	h := open(t, at, stub.Options{})
	for _, to := range []string{"/", "/projects/" + h.id + at} {
		h.Env.Go(to)
		h.Settle(t)
	}
	h.button(h.tr("deleteSkill"))
	h.shows(h.tr("cancel"))
}

func TestProjectAddSkillPanels(t *testing.T) {
	h := open(t, "", stub.Options{})
	for menu, title := range map[string]string{
		"createCustomSkill":  "createCustomSkill",
		"importFromFile":     "importFromFile",
		"importRemoteSource": "importFromGitRepository",
	} {
		h.click(h.tr("add"))
		h.click(h.tr(menu))  //keys: createCustomSkill importFromFile importRemoteSource
		h.shows(h.tr(title)) //keys: createCustomSkill importFromFile importFromGitRepository
		h.click("postgres")
		h.hides(h.tr(title)) //keys: createCustomSkill importFromFile importFromGitRepository
	}
}
