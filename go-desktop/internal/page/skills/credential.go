package skills

// components/source-credential-binding-dialog.tsx and
// pages/settings/components/create-credential-dialog.tsx.

import (
	"context"
	"net/url"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

const githubTokenURL = "https://github.com/settings/tokens/new?scopes=repo,read:org&description=aghub"

// BindCredential picks the credential that reads source.
func (d *Dialogs) BindCredential(source string) {
	e, t := d.e, d.e.T
	host := ""
	if u, err := url.Parse(source); err == nil {
		host = u.Host
	}
	picked, pending, creating := ui.NewSignal(""), ui.NewSignal(false), ui.NewSignal(false)

	d.show(func(open *ui.Signal[bool]) {
		credentials := page.Use(e, query.Credentials(e.API))
		bindings := page.Use(e, query.SourceBindings(e.API))
		bind := func(id string) {
			if id == "" || pending.Peek() {
				return
			}
			pending.Set(true)
			go func() {
				_, err := e.API.BindSource(context.Background(), api.SourceCredentialBindingRequest{Source: source, CredentialID: &id})
				if err == nil {
					e.Queries.CredentialsChanged()
				}
				e.Post(func() {
					pending.Set(false)
					if err != nil {
						// React names no reason.
						e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: t.T("sourceCredentialBindingError"), Description: err.Error()})
						return
					}
					d.toast(kit.StatusSuccess, t.T("sourceCredentialBound"))
					open.Set(false)
				})
			}()
		}
		ids := func() []string {
			var out []string
			for _, c := range credentials.State().Data {
				out = append(out, c.ID)
			}
			return out
		}
		// preset is the source's binding, else the credential named its host.
		preset := func() string {
			for _, b := range bindings.State().Data {
				if b.Source == source && b.CredentialID != nil {
					return *b.CredentialID
				}
			}
			for _, c := range credentials.State().Data {
				if host != "" && c.Name == host {
					return c.ID
				}
			}
			return ""
		}
		ui.Watch(preset, func(id, was string) {
			if picked.Peek() == was {
				picked.Set(id)
			}
		})
		kit.Modal(open, kit.ModalOptions{Title: t.T("bindCredentialToSource"), Close: t.T("menu.close")}, func() {
			ui.Column().Style(s.Padding(kit.Space2, 5), s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				// No gap: React's label is inline, which space-y-1 does not move.
				ui.Column().Style(s.Align(s.Stretch)).Children(func() {
					kit.Label(t.T("source"))
					kit.Line(source, kit.TextXS, kit.LineXS, kit.Muted).Style(
						s.Font("monospace"), s.Padding(kit.Space1_5, kit.Space2), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary),
					).Tooltip(source)
				})
				type shown struct {
					ids, why string
					loaded   bool
				}
				kit.DynamicOn(func() shown {
					st := credentials.State()
					v := shown{ids: strings.Join(ids(), "\x00"), loaded: st.HasData}
					if !st.HasData && st.Err != nil {
						v.why = st.Err.Error()
					}
					return v
				}, func(v shown) {
					switch {
					case v.why != "":
						// Not the same as there being no credential.
						d.loadFailed(credentials.State().Err, func() { credentials.Refetch() })
					case !v.loaded:
						kit.Spinner(16)
					case v.ids == "":
						kit.Text(t.T("noCredentialsAvailable"), kit.TextSm, kit.LineSm, kit.Muted).Style(
							s.Padding(kit.Space2, kit.Space3), s.Radius(kit.RadiusSm), s.BorderWidth(1), s.BorderColor(kit.Border),
							s.Background(kit.SurfaceSecondary),
						)
					default:
						ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
							label := kit.Label(t.T("selectCredential"))
							kit.SelectBox(picked, ui.Untrack(ids), kit.SelectOptions{Secondary: true, Name: d.credentialName(credentials)}).
								LabelledBy(label).Disabled(pending.Get)
						})
					}
				})
			})
		}, func() {
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() {
				if !pending.Peek() {
					open.Set(false)
				}
			})
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("createCredentialAndBind"), func() { creating.Set(true) }).Disabled(pending.Get)
			kit.Button(kit.Primary, kit.ButtonMd, "", t.T("bind"), func() { bind(picked.Peek()) }).
				Disabled(func() bool { return pending.Get() || !slices.Contains(ids(), picked.Get()) })
		})
		d.createCredential(creating, host, func(id string) {
			picked.Set(id)
			bind(id)
		})
	})
}

func (d *Dialogs) credentialName(q *page.Query[[]api.CredentialResponse]) func(string) string {
	return func(id string) string {
		for _, c := range q.State().Data {
			if c.ID == id {
				return c.Name
			}
		}
		return id
	}
}

// createCredential is the dialog that stores a token, shown while open is true;
// each opening starts empty, the name as defaultName.
func (d *Dialogs) createCredential(open *ui.Signal[bool], defaultName string, created func(id string)) {
	kit.DynamicOn(open.Get, func(on bool) {
		if on {
			d.credentialForm(open, defaultName, created)
		}
	})
}

func (d *Dialogs) credentialForm(open *ui.Signal[bool], defaultName string, created func(id string)) {
	e, t := d.e, d.e.T
	name, token := ui.NewSignal(defaultName), ui.NewSignal("")
	tried, pending := ui.NewSignal(false), ui.NewSignal(false)
	missing := func(v *ui.Signal[string]) bool { return tried.Get() && strings.TrimSpace(v.Get()) == "" }
	submit := func() {
		req := api.CreateCredentialRequest{Name: strings.TrimSpace(name.Peek()), Token: strings.TrimSpace(token.Peek())}
		tried.Set(true)
		if req.Name == "" || req.Token == "" || pending.Peek() {
			return
		}
		pending.Set(true)
		go func() {
			res, err := e.API.CreateCredential(context.Background(), req)
			if err == nil {
				e.Queries.CredentialsChanged()
			}
			e.Post(func() {
				pending.Set(false)
				// What was typed stays for another try.
				if err != nil {
					d.toast(kit.StatusDanger, err.Error())
					return
				}
				open.Set(false)
				created(res.ID)
			})
		}()
	}
	kit.Modal(open, kit.ModalOptions{Title: t.T("createCredential"), Close: t.T("menu.close")}, func() {
		ui.Column().Style(s.Padding(kit.Space2, 5), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			kit.Form(func() {
				kit.Field(t.T("credentialName"), kit.FieldOptions{Required: true, Error: func() string {
					if missing(name) {
						return t.T("validationCredentialNameRequired")
					}
					return ""
				}}, func() ui.Element {
					in := kit.Input(name, true)
					in.Placeholder(t.T("credentialNamePlaceholder"))
					return in.Element
				})
				ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
					var label ui.Element
					ui.Row().Style(s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
						ui.Row().Style(s.Gap(kit.Space0_5)).Children(func() {
							label = kit.Label(t.T("credentialToken"))
							kit.Text("*", kit.TextSm, kit.LineSm, kit.Danger)
						})
						c := ui.Current()
						kit.Link(t.T("credentialTokenGenerate"), func() {
							c.OpenURLThen(githubTokenURL, func(err error) {
								if err != nil {
									d.toast(kit.StatusDanger, err.Error())
								}
							})
						}).Style(s.FontSize(kit.TextXS), s.FontWeight(s.Regular))
					})
					bad := func() bool { return missing(token) }
					label.Style(s.When(bad, s.TextColor(kit.Danger)))
					in := kit.Input(token, true)
					in.Password(true).Placeholder(t.T("credentialTokenPlaceholder"))
					in.LabelledBy(label).Invalid(bad).Style(kit.InvalidOutline(bad))
					ui.Show(func() bool { return missing(token) }, func() {
						kit.ErrorText(t.T("validationCredentialTokenRequired")).Style(s.PaddingX(kit.Space1))
					})
				})
			}, submit).Style(s.Gap(kit.Space6)) // the React form's Fieldset
		})
	}, func() {
		kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) })
		kit.Button(kit.Primary, kit.ButtonMd, "", t.T("create"), submit).Disabled(pending.Get)
	})
}
