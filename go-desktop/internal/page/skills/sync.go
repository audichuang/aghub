package skills

// components/sync-github-skill-dialog.tsx.

import (
	"context"
	"errors"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// Sync replaces the copies of g's skill with what sourceURL holds now.
// skillPath is where the lock says it lives in the repository, "" if unsaid.
func (d *Dialogs) Sync(g page.SkillGroup, sourceURL, skillPath, projectPath string) {
	e, t := d.e, d.e.T
	name, scope := g.Items[0].Name, sourceOf(g.Items[0])
	var paths []string
	for _, sk := range g.Items {
		if p := deref(sk.SourcePath); p != "" {
			paths = append(paths, p)
		}
	}
	private, scanning, syncing := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	credential, branch := ui.NewSignal(""), ui.NewSignal("")
	found := ui.NewSignalFunc[*api.GitScanResponse](nil, nil)
	failure := ui.NewSignal("")
	adding, preview := ui.NewSignal(false), ui.NewSignal(false)

	matched := func() *api.GitScanSkillEntry {
		res := found.Get()
		if res == nil {
			return nil
		}
		slash := func(p string) string { return strings.ReplaceAll(p, `\`, "/") }
		want := slash(skillPath)
		for i, sk := range res.Skills {
			p := slash(sk.Path)
			if want == "" && sk.Name == name ||
				want != "" && (p == want || strings.HasPrefix(p, want+"/") || strings.HasPrefix(want, p+"/")) {
				return &res.Skills[i]
			}
		}
		return nil
	}

	d.show(func(open *ui.Signal[bool]) {
		credentials := page.Use(e, query.Credentials(e.API))
		var via api.ZIPNote // the web's ZIP stood in for git
		// scan reads the repository, again on another branch in the same session.
		scan := func(on string) {
			if scanning.Peek() {
				return
			}
			req := api.GitScanRequest{URL: sourceURL, CredentialID: ptr(credential.Peek()), Branch: ptr(on)}
			if res := found.Peek(); res != nil && on != "" {
				req.SessionID = &res.SessionID
			}
			scanning.Set(true)
			failure.Set("")
			client := e.API
			go func() {
				var res api.GitScanResponse
				header, err := logic.ForwardForSource(client, sourceURL)
				if err == nil {
					res, err = client.GitScan(via.Context(context.Background()), req, header)
				}
				e.Post(func() {
					scanning.Set(false)
					if err != nil {
						// Back to the start, as React: the session may be gone.
						failure.Set(err.Error())
						found.Set(nil)
						return
					}
					branch.Set(res.CurrentBranch)
					found.Set(&res)
				})
			}()
		}
		var send func(logic.Consent)
		send = func(c logic.Consent) {
			m, res := matched(), found.Peek()
			if m == nil || syncing.Peek() || scanning.Peek() {
				return
			}
			req := api.GitSyncRequest{
				SessionID: res.SessionID, Name: name, Scope: scope, ProjectRoot: ptr(projectPath),
				SkillPath: m.Path, SourcePaths: paths,
				OverwriteEdits: c.Overwrite, AcceptFindings: c.Accept, Judged: c.Judged,
			}
			syncing.Set(true)
			failure.Set("")
			go func() {
				out, err := e.API.GitSync(via.Context(context.Background()), req)
				// React reports a success it was told did not happen.
				if err == nil && !out.Success {
					why := deref(out.Error)
					if why == "" {
						why = t.T("unknownError")
					}
					err = errors.New(why)
				}
				e.Queries.SkillFilesRewritten()
				e.Post(func() {
					syncing.Set(false)
					if err != nil {
						// The server keeps the scan, so a yes sends what was looked at.
						if e.ResolveError(name, err, c, send) {
							return
						}
						failure.Set(e.Why(api.ErrorCode(err), err.Error()))
						return
					}
					d.toast(kit.StatusSuccess, page.ViaZIP(t, t.T("skillSyncedSuccessfully"), &via))
					open.Set(false)
				})
			}()
		}
		sync := func() { send(logic.Consent{}) }
		idle := func() bool { return found.Get() == nil }
		// The dialog stays while the files are being replaced.
		ui.Watch(open.Get, func(on, _ bool) {
			if !on && syncing.Peek() {
				open.Set(true)
			}
		})
		kit.Modal(open, kit.ModalOptions{Title: t.T("syncSkill"), Width: dialogWidth, Close: t.T("menu.close")}, func() {
			ui.Column().Style(bodyInset, s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				kit.Field(t.T("githubRepoUrl"), kit.FieldOptions{}, func() ui.Element {
					in := kit.Input(ui.NewSignal(sourceURL), true)
					in.ReadOnly(true).Style(s.Font("monospace"))
					return in.Element
				})
				kit.CheckboxFadingLabel(private, t.T("privateRepo"), kit.CheckOptions{Secondary: true}).
					Disabled(func() bool { return !idle() || scanning.Get() }).
					OnChange(func() {
						if !private.Peek() {
							credential.Set("")
						}
					})
				kit.DynamicOn(func() string {
					if !private.Get() {
						return ""
					}
					// The options are fixed once a SelectBox is made.
					ids := "\x00"
					for _, c := range credentials.State().Data {
						ids += c.ID + "\x00"
					}
					if err := credentials.State().Err; err != nil && !credentials.State().HasData {
						return err.Error()
					}
					return ids
				}, func(key string) {
					switch {
					case key == "":
					case !strings.HasPrefix(key, "\x00"):
						d.loadFailed(credentials.State().Err, func() { credentials.Refetch() })
					default:
						var ids []string
						for _, c := range credentials.State().Data {
							ids = append(ids, c.ID)
						}
						ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
							label := kit.Label(t.T("selectCredential"))
							kit.SelectBox(credential, ids, kit.SelectOptions{
								Secondary: true, Name: d.credentialName(credentials),
								Action: t.T("addToken"), OnAction: func() { adding.Set(true) },
							}).LabelledBy(label).Disabled(func() bool { return !idle() || scanning.Get() })
						})
					}
				})
				kit.DynamicOn(failure.Get, func(why string) {
					if why != "" {
						kit.Notice(kit.NoticeOptions{Status: kit.StatusDanger, Description: why})
					}
				})
				kit.DynamicOn(func() string {
					if res := found.Get(); res != nil {
						return strings.Join(res.Branches, "\x00")
					}
					return ""
				}, func(joined string) {
					if joined == "" {
						return
					}
					branches := strings.Split(joined, "\x00")
					ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
						label := kit.Label(t.T("branch"))
						kit.SelectBox(branch, branches, kit.SelectOptions{Secondary: true}).LabelledBy(label).
							Disabled(func() bool { return scanning.Get() || syncing.Get() })
					})
				})
				ui.Watch(branch.Get, func(on, _ string) {
					if res := found.Peek(); res != nil && on != res.CurrentBranch && slices.Contains(res.Branches, on) {
						scan(on)
					}
				})
				ui.Show(func() bool { return scanning.Get() && found.Get() != nil }, func() {
					d.busy(t.T("switchingBranch"))
				})
				ui.Show(func() bool { return scanning.Get() && found.Get() == nil }, func() {
					d.busy(t.T("scanningRepo"))
				})
				ui.Dynamic(func() {
					if found.Get() == nil {
						return
					}
					d.scanMatch(matched(), func() { preview.Set(true) })
				})
			})
		}, func() {
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) }).Disabled(syncing.Get)
			kit.DynamicOn(idle, func(start bool) {
				if start {
					kit.Button(kit.Primary, kit.ButtonMd, "", t.T("scanRepo"), func() { scan("") }).
						Disabled(func() bool { return scanning.Get() || private.Get() && credential.Get() == "" })
					return
				}
				kit.PendingLabelButton(kit.Primary, kit.ButtonMd, t.T("confirm"), t.T("syncingSkill"), syncing.Get, sync).
					Disabled(func() bool { return matched() == nil || scanning.Get() })
			})
		})
		kit.DynamicOn(preview.Get, func(on bool) {
			if on {
				d.scanPreview(preview, matched())
			}
		})
		d.createCredential(adding, "", credential.Set)
	})
}

func (d *Dialogs) busy(label string) {
	ui.Row().Style(s.Gap(kit.Space3), s.Padding(kit.Space4, 0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		kit.Spinner(24)
		kit.Text(label, kit.TextSm, kit.LineSm, kit.Muted)
	})
}

func (d *Dialogs) scanMatch(m *api.GitScanSkillEntry, preview func()) {
	t := d.e.T
	if m == nil {
		ui.Row().Style(s.Gap(kit.Space2), s.Padding(kit.Space3), s.Align(s.Center), s.Radius(kit.Radius), s.BorderWidth(1), s.BorderColor(kit.Border)).Children(func() {
			kit.Icon("XCircle", 16, kit.Warning)
			kit.Text(t.T("skillNotFoundInRepo"), kit.TextSm, kit.LineSm, kit.Muted)
		})
		return
	}
	ui.Column().Style(s.Align(s.Stretch)).Children(func() {
		kit.Line(strings.ToUpper(t.T("skillFoundInRepo")), kit.TextXS, kit.LineXS, kit.Muted).
			Style(s.FontWeight(s.Medium), s.LetterSpacing(.3), s.MarginBottom(kit.Space2))
		card := ui.ButtonBase().Style(
			s.Padding(kit.Space3), s.Gap(kit.Space3), s.Align(s.Start), s.Justify(s.Start), s.Radius(kit.Radius), s.Cursor(s.CursorPointer),
			s.BorderWidth(1), s.BorderColor(kit.Accent.Alpha(.3)), s.Background(kit.Accent.Alpha(.05)), s.Hover(s.Background(kit.Accent.Alpha(.1))),
		).Label(m.Name).OnClick(preview)
		// The card's Align does not take effect on a ButtonBase, so each icon
		// places itself.
		card.Children(func() {
			kit.Icon("BookOpen", 16, kit.Accent).Style(s.AlignSelf(s.Start), s.MarginTop(kit.Space0_5))
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Start)).Children(func() {
				ui.Row().Style(s.Wrap(true), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
					kit.Text(m.Name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
					if v := deref(m.Version); v != "" {
						kit.TextChip(kit.Default, "v"+v)
					}
					if a := deref(m.Author); a != "" {
						kit.TextChip(kit.Default, a)
					}
				})
				if m.Description != "" {
					kit.Text(m.Description, kit.TextSm, kit.LineSm, kit.Muted).Style(s.MarginTop(kit.Space1))
				}
			})
			kit.Icon("Eye", 16, kit.Muted).Style(s.AlignSelf(s.Start), s.MarginTop(kit.Space0_5))
		})
	})
}

func (d *Dialogs) scanPreview(open *ui.Signal[bool], m *api.GitScanSkillEntry) {
	t := d.e.T
	if m == nil {
		return
	}
	kit.Modal(open, kit.ModalOptions{Title: m.Name, Close: t.T("menu.close")}, func() {
		ui.Column().Style(bodyInset, s.Gap(kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			part := func(label, value string, mono bool) {
				if value == "" {
					return
				}
				ui.Column().Style(s.Align(s.Stretch)).Children(func() {
					kit.Line(strings.ToUpper(label), kit.TextXS, kit.LineXS, kit.Muted).
						Style(s.FontWeight(s.Medium), s.LetterSpacing(.3), s.MarginBottom(kit.Space1))
					if mono {
						kit.Text(value, kit.TextXS, kit.LineXS, kit.Muted).Style(s.Font("monospace"), s.BreakAll(true))
						return
					}
					kit.Text(value, kit.TextSm, kit.LineSm, kit.Foreground)
				})
			}
			part(t.T("description"), m.Description, false)
			part(t.T("version"), deref(m.Version), false)
			part(t.T("author"), deref(m.Author), false)
			part(t.T("source"), m.Path, true)
		})
	}, func() {
		kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) })
	})
}
