package skillimport

import (
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// SyncOptions describe a SyncDialog.
type SyncOptions struct {
	// Items are the installs of the one skill, the rows of its group. There is
	// at least one.
	Items []api.SkillResponse
	// SourceURL is the repository the skill came from.
	SourceURL string
	// SkillPath is where the skill is in it, "" when the lock does not say.
	SkillPath string
	// ProjectPath is the project of a project skill.
	ProjectPath string
}

type syncDialog struct {
	e    *page.Env
	o    SyncOptions
	open *ui.Signal[bool]

	private              *ui.Signal[bool]
	credential           *ui.Signal[string]
	scan                 *ui.Signal[*api.GitScanResponse]
	scanning, switching  *ui.Signal[bool]
	syncing, previewing  *ui.Signal[bool]
	scanError, syncError *ui.Signal[string]
	token                *credentialDialog
	via                  api.ZIPNote // the web's ZIP stood in for git
	// closed drops the answers of an opening that is over.
	closed bool
}

// SyncDialog is SyncGithubSkillDialog, shown while open is true.
func SyncDialog(e *page.Env, open *ui.Signal[bool], o SyncOptions) {
	syncing := ui.NewSignal(false)
	busyDialog(open, syncing, func() {
		d := &syncDialog{
			e: e, o: o, open: open, private: ui.NewSignal(false), credential: ui.NewSignal(""),
			scan: ui.NewSignal[*api.GitScanResponse](nil), scanning: ui.NewSignal(false), switching: ui.NewSignal(false),
			syncing: syncing, previewing: ui.NewSignal(false), scanError: ui.NewSignal(""), syncError: ui.NewSignal(""),
		}
		d.token = newCredentialDialog(e, d.credential.Set)
		ui.OnCleanup(func() { d.closed = true })
		ui.Watch(d.private.Get, func(private, _ bool) {
			if !private {
				d.credential.Set("")
			}
		})
		d.view()
	})
}

// matched is the skill of the scan that is the one being synced.
func (d *syncDialog) matched(res *api.GitScanResponse) *api.GitScanSkillEntry {
	if res == nil {
		return nil
	}
	wanted := strings.ReplaceAll(d.o.SkillPath, "\\", "/")
	i := slices.IndexFunc(res.Skills, func(skill api.GitScanSkillEntry) bool {
		if wanted == "" {
			return skill.Name == d.o.Items[0].Name
		}
		path := strings.ReplaceAll(skill.Path, "\\", "/")
		return path == wanted || strings.HasPrefix(path, wanted+"/") || strings.HasPrefix(wanted, path+"/")
	})
	if i < 0 {
		return nil
	}
	return &res.Skills[i]
}

func (d *syncDialog) scanRepo(branch string) {
	body := api.GitScanRequest{URL: d.o.SourceURL}
	if id := d.credential.Peek(); id != "" {
		body.CredentialID = &id
	}
	if branch == "" {
		d.scanning.Set(true)
	} else {
		d.switching.Set(true)
		body.Branch, body.SessionID = &branch, &d.scan.Peek().SessionID
	}
	d.scanError.Set("")
	d.syncError.Set("")
	client := d.e.API
	async(d.e, func(ctx context.Context) (api.GitScanResponse, error) {
		header, err := logic.ForwardForSource(client, body.URL)
		if err != nil {
			return api.GitScanResponse{}, err
		}
		return client.GitScan(d.via.Context(ctx), body, header)
	}, func(res api.GitScanResponse, err error) {
		if d.closed {
			return
		}
		d.scanning.Set(false)
		d.switching.Set(false)
		if err != nil {
			d.scanError.Set(reason(err))
			d.scan.Set(nil)
			return
		}
		d.scan.Set(&res)
	})
}

func (d *syncDialog) sync() { d.send(logic.Consent{}) }

func (d *syncDialog) send(c logic.Consent) {
	res := d.scan.Peek()
	skill := d.matched(res)
	if skill == nil || d.syncing.Peek() || d.switching.Peek() {
		return
	}
	e := d.e
	item := d.o.Items[0]
	scope := "global"
	if item.Source != nil {
		scope = string(*item.Source)
	}
	paths := []string{}
	for _, install := range d.o.Items {
		if install.SourcePath != nil && *install.SourcePath != "" {
			paths = append(paths, *install.SourcePath)
		}
	}
	body := api.GitSyncRequest{
		SessionID: res.SessionID, Name: item.Name, Scope: scope, ProjectRoot: projectRoot(d.o.ProjectPath),
		SkillPath: skill.Path, SourcePaths: paths,
		OverwriteEdits: c.Overwrite, AcceptFindings: c.Accept, Judged: c.Judged,
	}
	d.syncing.Set(true)
	d.syncError.Set("")
	async(e, func(ctx context.Context) (api.GitSyncResponse, error) {
		return e.API.GitSync(d.via.Context(ctx), body)
	}, func(res api.GitSyncResponse, err error) {
		// A request that failed may still have written something.
		e.Queries.SkillFilesRewritten()
		// The server keeps the scan, so a yes sends what was looked at.
		if err != nil && e.ResolveError(item.Name, err, c, d.send) {
			d.syncing.Set(false)
			return
		}
		problem := ""
		switch {
		case err != nil:
			problem = e.Why(api.ErrorCode(err), reason(err))
		case !res.Success:
			problem = e.T.T("skillUpdateApplyError")
			if res.Error != nil {
				problem = said(*res.Error)
			}
		}
		d.syncing.Set(false)
		if problem == "" {
			e.Toast(kit.ToastOptions{Status: kit.StatusSuccess, Title: page.ViaZIP(e.T, e.T.T("skillSyncedSuccessfully"), &d.via)})
			d.open.Set(false)
			return
		}
		if d.closed {
			e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: problem})
			return
		}
		d.syncError.Set(problem)
	})
}

func alert(message func() string) {
	kit.DynamicOn(message, func(text string) {
		if text != "" {
			kit.Notice(kit.NoticeOptions{Status: kit.StatusDanger, Description: text})
		}
	})
}

func (d *syncDialog) view() {
	t := d.e.T
	// idle is before a scan has answered: the source and its credential can
	// still change.
	idle := func() bool { return d.scan.Get() == nil && !d.scanning.Get() }
	kit.ModalBusy(d.open, kit.ModalOptions{Title: t.T("syncSkill"), Width: 512, Close: t.T("menu.close")}, d.syncing.Get, func() {
		ui.Column().Style(s.Padding(kit.Space4, bodyInset(kit.Space4)), s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true), s.TextColor(kit.Foreground)).Children(func() {
			kit.Field(t.T("githubRepoUrl"), kit.FieldOptions{}, func() ui.Element {
				address := ui.NewSignal(redact(d.o.SourceURL))
				return kit.Input(address, true).ReadOnly(true).Element.Style(s.Font("monospace"))
			})
			private := kit.Checkbox(d.private, "", kit.CheckOptions{Secondary: true}).Label(t.T("privateRepo")).Disabled(func() bool { return !idle() })
			private.Children(func() {
				// HeroUI fades a disabled label twice, on its own and with the whole.
				kit.Line(t.T("privateRepo"), kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Disabled(s.Opacity(.5)))
			})
			ui.Show(d.private.Get, func() {
				withCredentials(d.e, func(c credentialChoices) {
					kit.Field(t.T("selectCredential"), kit.FieldOptions{Disabled: func() bool { return !idle() }}, func() ui.Element {
						return kit.SelectBox(d.credential, c.ids(), kit.SelectOptions{
							Secondary: true, Name: c.name, Placeholder: t.T("selectCredential"),
							Action: t.T("addToken"), OnAction: func() { d.token.show("") },
						})
					})
				})
			})
			alert(d.scanError.Get)
			alert(d.syncError.Get)
			kit.DynamicOn(d.scan.Get, d.result)
			ui.Show(d.scanning.Get, func() {
				ui.Row().Style(s.Gap(kit.Space3), s.Align(s.Center), s.Justify(s.Center), s.PaddingY(kit.Space4)).Children(func() {
					kit.Spinner(24)
					kit.Text(t.T("scanningRepo"), kit.TextSm, kit.LineSm, kit.Muted)
				})
			})
		})
	}, func() {
		kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { d.open.Set(false) }).Disabled(d.syncing.Get)
		kit.DynamicOn(func() bool { return d.scan.Get() == nil }, func(beforeScan bool) {
			if beforeScan {
				kit.Button(kit.Primary, kit.ButtonMd, "", t.T("scanRepo"), func() { d.scanRepo("") }).
					Disabled(func() bool { return d.scanning.Get() || d.private.Get() && d.credential.Get() == "" })
				return
			}
			kit.DynamicOn(d.syncing.Get, func(syncing bool) {
				if syncing {
					running(t.T("syncingSkill"))
					return
				}
				kit.Button(kit.Primary, kit.ButtonMd, "", t.T("confirm"), d.sync).
					Disabled(func() bool { return d.switching.Get() || d.matched(d.scan.Get()) == nil })
			})
		})
	})
	d.token.view()
	kit.DynamicOn(d.previewing.Get, func(open bool) {
		if skill := d.matched(d.scan.Peek()); open && skill != nil {
			previewSkill(d.e, d.previewing, *skill)
		}
	})
}

// result is the branch select and the matched skill of a scan.
func (d *syncDialog) result(res *api.GitScanResponse) {
	if res == nil {
		return
	}
	t := d.e.T
	if len(res.Branches) > 0 {
		branch := ui.NewSignal(res.CurrentBranch)
		ui.Watch(branch.Get, func(chosen, _ string) {
			if chosen != res.CurrentBranch && slices.Contains(res.Branches, chosen) && !d.switching.Peek() {
				d.scanRepo(chosen)
			}
		})
		kit.Field(t.T("branch"), kit.FieldOptions{Disabled: func() bool { return d.switching.Get() || d.syncing.Get() }}, func() ui.Element {
			return kit.SelectBox(branch, res.Branches, kit.SelectOptions{Secondary: true, Value: func(value string) {
				kit.DynamicOn(d.switching.Get, func(switching bool) {
					if switching {
						ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
							kit.Spinner(16)
							kit.Line(t.T("switchingBranch"), kit.TextSm, kit.LineSm, kit.Foreground)
						})
						return
					}
					kit.Line(value, kit.TextSm, kit.LineSm, kit.Foreground)
				})
			}})
		})
	}
	skill := d.matched(res)
	if skill == nil {
		ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.Padding(kit.Space3), s.Radius(kit.Radius), s.BorderWidth(1), s.BorderColor(kit.Border)).Children(func() {
			kit.Icon("XCircle", 16, kit.Warning)
			kit.Text(t.T("skillNotFoundInRepo"), kit.TextSm, kit.LineSm, kit.Muted)
		})
		return
	}
	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
		kit.Text(strings.ToUpper(t.T("skillFoundInRepo")), kit.TextXS, kit.LineXS, kit.Muted).Style(s.FontWeight(s.Medium))
		match := ui.ButtonBase().OnClick(func() { d.previewing.Set(true) }).Label(skill.Name)
		match.Style(
			s.Gap(kit.Space3), s.Align(s.Start), s.Padding(kit.Space3), s.Radius(kit.Radius), s.BorderWidth(1), s.BorderColor(kit.Accent.Alpha(.3)),
			s.Background(kit.Accent.Alpha(.05)), s.Hover(s.Background(kit.Accent.Alpha(.1))), s.Cursor(s.CursorPointer),
		)
		match.Children(func() {
			kit.Icon("BookOpen", 16, kit.Accent).Style(s.MarginTop(kit.Space0_5), s.AlignSelf(s.Start))
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
				ui.Row().Style(s.Wrap(true), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
					kit.Text(skill.Name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Shrink(1))
					if skill.Version != nil && *skill.Version != "" {
						kit.StatusChip("v"+*skill.Version, kit.StatusDefault, kit.ChipSecondary)
					}
					if skill.Author != nil && *skill.Author != "" {
						kit.StatusChip(*skill.Author, kit.StatusDefault, kit.ChipSecondary)
					}
				})
				if skill.Description != "" {
					kit.Text(skill.Description, kit.TextSm, kit.LineSm, kit.Muted)
				}
			})
			kit.Icon("Eye", 16, kit.Muted).Style(s.MarginTop(kit.Space0_5), s.AlignSelf(s.Start))
		})
	})
}
