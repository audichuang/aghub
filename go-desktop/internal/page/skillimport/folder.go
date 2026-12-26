package skillimport

import (
	"cmp"
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"

	mygo "github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// FolderOptions describe an ImportFolderPanel.
type FolderOptions struct {
	// ProjectPath is the project the skill goes into, "" for the global scope.
	ProjectPath string
	// OnDone leaves the panel: cancel, or every agent got the skill.
	OnDone func()
	// Pick asks for a folder or a skill file, "" when the user cancels. It may
	// block. nil is the system's dialog.
	Pick func(directory bool) (string, error)
}

func systemPick(parent *mygo.Window, directory bool) (string, error) {
	o := mygo.OpenDialogOptions{Parent: parent, Directory: directory}
	if !directory {
		o.Filters = []mygo.FileFilter{
			{Name: "Skill Files", Extensions: []string{"zip", "skill", "json", "toml", "yaml", "yml"}},
			{Name: "All Files", Extensions: []string{"*"}},
		}
	}
	paths, err := mygo.Dialog.Open(o)
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// ImportFolderPanel is ImportSkillPanel.
func ImportFolderPanel(e *page.Env, o FolderOptions) {
	t := e.T
	f := newAgentForm(e)
	path := ui.NewSignal("")

	choose := func(directory bool) {
		pick := o.Pick
		if pick == nil {
			// Without a parent the dialog can hide behind the app.
			parent := mygo.CurrentWindow()
			pick = func(directory bool) (string, error) { return systemPick(parent, directory) }
		}
		async(e, func(context.Context) (string, error) { return pick(directory) }, func(chosen string, err error) {
			switch {
			case err != nil:
				f.failure.Set(t.T("importError", "error", reason(err)))
			case chosen != "":
				path.Set(chosen)
			}
		})
	}
	var send func(accept bool, judged map[string]string)
	send = func(accept bool, judged map[string]string) {
		f.submitted.Set(true)
		body := api.ImportSkillRequest{Path: strings.TrimSpace(path.Peek()), AcceptFindings: accept, Judged: judged}
		if body.Path == "" {
			return
		}
		// Every agent is refused for the same content: ask about it once.
		var refused atomic.Pointer[api.ErrorBody]
		f.settled = func() {
			if r := refused.Load(); r != nil && !accept {
				e.AskFindings([]logic.Stopped{{Skill: cmp.Or(r.Skill, filepath.Base(body.Path)), Code: r.Code, Findings: r.Findings}},
					func() { send(true, r.Judged) })
			}
		}
		f.send("importError", func(ctx context.Context, agent string) error {
			_, err := e.API.ImportSkill(ctx, agent, body, o.ProjectPath)
			if r := api.ErrorBodyOf(err); r != nil && logic.IsAuditCode(r.Code) {
				refused.Store(r)
			}
			return err
		}, o.OnDone)
	}
	submit := func() { send(false, nil) }

	scroller(func() {
		errorAlert(f.failure.Get)
		panelCard(t.T("importFromFile"), func() {
			withAgents(e, func(all []api.AgentInfo) {
				agents := mutable(all, scopeOf(o.ProjectPath))
				kit.Form(func() {
					kit.Fieldset("", func() {
						kit.Field(t.T("selectFileOrFolder"), kit.FieldOptions{Required: true, Error: f.required(path, t.T("validationPathRequired"))}, func() ui.Element {
							var input ui.Element
							row := ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center))
							row.Children(func() {
								in := kit.Input(path, true).Placeholder(t.T("selectedPath")).ReadOnly(true)
								input = in.Element.Style(s.Grow(1), s.Basis(s.Px(0)))
								kit.Button(kit.Secondary, kit.ButtonMd, "DocumentOutline", t.T("file"), func() { choose(false) })
								kit.Button(kit.Secondary, kit.ButtonMd, "FolderOpenOutline", t.T("folder"), func() { choose(true) })
							})
							return input
						})
					}, nil)
					kit.Fieldset("", func() { f.selector(agents) }, nil)
					ui.Row().Style(s.PaddingTop(kit.Space2), s.Gap(kit.Space2), s.Justify(s.End)).Children(func() {
						f.footer(agents, t.T("import"), t.T("importing"), o.OnDone, submit)
					})
				}, submit)
			})
		})
	})
}
