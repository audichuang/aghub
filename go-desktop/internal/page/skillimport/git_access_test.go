package skillimport_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// A scanned skill's clickable row is for the pointer: VoiceOver would read it
// as an unnamed group around the check box that does the same.
func TestGitImportRowIsNotAGroup(t *testing.T) {
	p, _ := open(t, stub.Options{}, func(e *page.Env) {
		skillimport.ImportGitPanel(e, skillimport.GitOptions{InitialURL: repoURL})
	}, nil)
	click(t, p, "掃描")
	wait(t, p, "the scan", func() bool { return p.HasText("release-checklist") })
	for _, a := range p.AccessAll() {
		// The height leaves out the window's own root.
		if a.Role == ui.RoleGroup && a.Name == "" && a.Bounds.H < 200 {
			t.Errorf("an unnamed group at %v", a.Bounds)
		}
	}
}
