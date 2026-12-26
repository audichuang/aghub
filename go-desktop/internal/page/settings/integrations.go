package settings

import (
	"cmp"
	"context"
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

const githubTokenURL = "https://github.com/settings/tokens/new?scopes=repo,read:org&description=aghub"

// editorIcons are the editors whose mark goes by another name.
var editorIcons = map[string]string{"vs_code_insiders": "vs_code", "fleet": "rust_rover", "anti_gravity": "antigravity"}

func (v *view) integrations() {
	editors := page.Use(v.e, query.CodeEditors(v.e.API))
	preferences := page.Use(v.e, query.IntegrationPreferences(v.e.Store))
	credentials := page.Use(v.e, query.Credentials(v.e.API))
	loading := func() bool {
		e, p := editors.State(), preferences.State()
		return !e.HasData && e.Err == nil || !p.HasData && p.Err == nil
	}
	kit.DynamicOn(loading, func(loading bool) {
		if loading {
			spinner(128)
			return
		}
		v.editorCard(editors, preferences)
		v.credentialCard(credentials)
	})
}

func (v *view) editorCard(editors *page.Query[[]api.ToolInfoDto], preferences *page.Query[logic.IntegrationPreferences]) {
	t := v.e.T
	// A preference that could not be read is not one nobody made.
	broken := func() bool { return editors.State().Err != nil || preferences.State().Err != nil }
	installed := func() []api.ToolInfoDto {
		return slices.DeleteFunc(slices.Clone(editors.State().Data), func(e api.ToolInfoDto) bool { return !e.Installed })
	}
	card().Children(func() {
		ui.Row().Style(s.Align(s.Center)).Children(func() {
			key := func() string {
				if broken() {
					return "\x00"
				}
				var ids []string
				for _, e := range installed() {
					ids = append(ids, e.ID)
				}
				return strings.Join(ids, " ")
			}
			kit.DynamicOn(key, func(key string) {
				label := texts(t.T("codeEditors"), t.T("codeEditorsDescription"))
				if key == "\x00" {
					label.Style(s.Grow(0), s.Basis(s.Auto))
					ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
						v.banner(t.T("codeEditorsLoadError"), true, func() {
							editors.Refetch()
							preferences.Refetch()
						})
					})
					return
				}
				v.editorSelect(ui.Untrack(installed), preferences)
			})
		})
	})
}

func (v *view) editorSelect(installed []api.ToolInfoDto, preferences *page.Query[logic.IntegrationPreferences]) {
	t := v.e.T
	choices := make([]logic.EditorChoice, len(installed))
	ids := make([]string, len(installed))
	for i, e := range installed {
		choices[i] = logic.EditorChoice{ID: e.ID, Installed: true}
		ids[i] = e.ID
	}
	name := func(id string) string {
		if i := slices.IndexFunc(installed, func(e api.ToolInfoDto) bool { return e.ID == id }); i >= 0 {
			return installed[i].Name
		}
		return id
	}
	selected := func() string { return logic.SelectedEditor(preferences.State().Data.CodeEditor, choices) }
	draw := func(id string) {
		ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.Grow(1), s.MinWidth(s.Px(0))).Children(func() {
			icon := id
			if alias, ok := editorIcons[id]; ok {
				icon = alias
			}
			page.AgentIcon(icon, name(id), page.IconXS, false)
			kit.Line(name(id), kit.TextSm, kit.LineSm, kit.Foreground)
		})
	}
	chosen := ui.NewSignal(ui.Untrack(selected))
	ui.Watch(selected, func(id, _ string) { chosen.Set(id) })
	// Value draws the empty choice too, so the placeholder is its to show.
	value := func(id string) {
		if id == "" {
			kit.Line(t.T("notAvailable"), kit.TextSm, kit.LineSm, kit.Muted)
			return
		}
		draw(id)
	}
	ui.Box().Style(s.Width(224), s.Align(s.Stretch), s.NoShrink(true), s.MarginLeft(kit.Space4)).Children(func() {
		box := kit.SelectBox(chosen, ids, kit.SelectOptions{
			Secondary: true, NoMark: true, Name: name, Content: draw, Value: value,
		}).Label(t.T("codeEditors"))
		box.Disabled(len(ids) == 0)
	})
	ui.Watch(chosen.Get, func(id, _ string) {
		if id == "" || id == ui.Untrack(selected) {
			return
		}
		if err := v.e.Queries.SetCodeEditor(v.e.Store, id); err != nil {
			chosen.Set(ui.Untrack(selected))
			v.failure(t.T("codeEditorSaveError"))
		}
	})
}

func (v *view) credentialCard(credentials *page.Query[[]api.CredentialResponse]) {
	t := v.e.T
	creating := ui.NewSignal(false)
	deleting := ui.NewSignal(false)
	pending := ui.NewSignal(false)
	target := ""

	kit.Card().Style(s.Padding(0), s.Gap(0)).Children(func() {
		ui.Row().Style(s.Padding(kit.Space4), s.Gap(kit.Space4), s.Align(s.Start)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0))).Children(func() {
				kit.CardTitle(t.T("credentials"))
				kit.CardDescription(t.T("credentialsDescription"))
			})
			kit.Button(kit.Primary, kit.ButtonMd, "", t.T("createCredential"), func() { creating.Set(true) })
		})
		ui.Column().Style(s.Padding(kit.Space3, kit.Space4, kit.Space4, kit.Space4), s.Gap(kit.Space4), s.Align(s.Stretch)).Children(func() {
			// Over the rows of an earlier read too, which would pass for
			// current otherwise.
			message := func() string {
				if err := credentials.State().Err; err != nil {
					return err.Error()
				}
				return ""
			}
			kit.DynamicOn(message, func(message string) {
				if message != "" {
					// React's card puts 4 of its own under what space-y-4 leaves.
					ui.Column().Style(s.MarginBottom(kit.Space1), s.Align(s.Stretch)).Children(func() {
						v.failed(message, credentials.Refetch)
					})
				}
			})
			rows := func() []api.CredentialResponse { return credentials.State().Data }
			kit.DynamicOn(func() bool { return len(rows()) == 0 }, func(empty bool) {
				if empty {
					kit.EmptyTable(t.T("credentials"), []kit.Column{
						{Title: t.T("credentialName")}, {Title: t.T("credentialType")}, {HideTitle: true},
					}, func() { v.noCredentials(credentials) })
					return
				}
				kit.Table(t.T("credentials"), []kit.Column{
					{Title: t.T("credentialName")},
					{Title: t.T("credentialType"), Width: 76},
					{Width: 68, HideTitle: true},
				}, rows, func(c api.CredentialResponse) string { return c.ID }, func(c api.CredentialResponse, column int) {
					switch column {
					case 0:
						kit.Text(c.Name, kit.TextSm, kit.LineSm, kit.Foreground)
					case 1:
						kit.Text(t.T("githubCredential"), kit.TextSm, kit.LineSm, kit.Foreground)
					default:
						kit.IconOnly(kit.Tertiary, kit.ButtonSm, "TrashOutline", t.T("deleteCredential")+" "+c.Name, func() {
							target = c.ID
							deleting.Set(true)
						})
					}
				})
			})
		})
	})

	v.createCredential(creating)
	confirm := func() string {
		if pending.Get() {
			return t.T("deleting")
		}
		return t.T("delete")
	}
	kit.BusyAlertDialog(deleting, confirm, kit.AlertOptions{
		Title: t.T("deleteCredential"), Body: t.T("deleteCredentialConfirm"), Width: 420, Danger: true,
		Cancel: t.T("cancel"), Close: t.T("menu.close"),
		Pending: pending.Get,
		OnConfirm: func() {
			pending.Set(true)
			id := target
			v.run(func(ctx context.Context) error { return v.e.API.DeleteCredential(ctx, id) }, func(err error) {
				pending.Set(false)
				if err != nil {
					v.failure(cmp.Or(err.Error(), t.T("credentialDeleteFailed")))
					return
				}
				v.e.Queries.CredentialsChanged()
				deleting.Set(false)
				v.success(t.T("credentialDeleted"))
			})
		},
	})
}

// noCredentials is what the table says in place of rows; a failure has its
// banner above.
func (v *view) noCredentials(credentials *page.Query[[]api.CredentialResponse]) {
	kit.DynamicOn(func() int {
		state := credentials.State()
		switch {
		case state.Err != nil:
			return 2
		case !state.HasData:
			return 0
		}
		return 1
	}, func(phase int) {
		switch phase {
		case 0:
			spinner(84)
		case 1:
			ui.Row().Style(s.PaddingY(32), s.Justify(s.Center)).Children(func() {
				kit.Text(v.e.T.T("noCredentials"), kit.TextSm, kit.LineSm, kit.Muted)
			})
		}
	})
}

// createCredential is components/create-credential-dialog.tsx.
func (v *view) createCredential(open *ui.Signal[bool]) {
	t := v.e.T
	name, token := ui.NewSignal(""), ui.NewSignal("")
	submitted, pending := ui.NewSignal(false), ui.NewSignal(false)
	reset := func() {
		name.Set("")
		token.Set("")
		submitted.Set(false)
	}
	ui.Watch(open.Get, func(shown, _ bool) {
		if !shown {
			reset()
		}
	})
	missing := func(value *ui.Signal[string], message string) func() string {
		return func() string {
			if submitted.Get() && strings.TrimSpace(value.Get()) == "" {
				return message
			}
			return ""
		}
	}
	nameError := missing(name, t.T("validationCredentialNameRequired"))
	tokenError := missing(token, t.T("validationCredentialTokenRequired"))
	submit := func() {
		if pending.Peek() {
			return
		}
		submitted.Set(true)
		body := api.CreateCredentialRequest{Name: strings.TrimSpace(name.Peek()), Token: strings.TrimSpace(token.Peek())}
		if body.Name == "" || body.Token == "" {
			return
		}
		pending.Set(true)
		v.run(func(ctx context.Context) error {
			_, err := v.e.API.CreateCredential(ctx, body)
			return err
		}, func(err error) {
			pending.Set(false)
			if err != nil {
				// What was typed stays for another try.
				v.failure(cmp.Or(err.Error(), t.T("credentialCreateError")))
				return
			}
			v.e.Queries.CredentialsChanged()
			reset()
			open.Set(false)
			v.success(t.T("credentialCreated"))
		})
	}

	kit.Modal(open, kit.ModalOptions{Title: t.T("createCredential"), Close: t.T("menu.close")}, func() {
		form := kit.Form(func() {
			kit.Field(t.T("credentialName"), kit.FieldOptions{Required: true, Error: nameError}, func() ui.Element {
				return kit.Input(name, true).Placeholder(t.T("credentialNamePlaceholder")).Element
			})
			v.tokenField(token, tokenError)
		}, submit)
		// The dialog body's p-2 and the fieldset's gap.
		form.Style(s.Padding(kit.Space2, kit.Space1), s.Gap(kit.Space6))
	}, func() {
		kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) })
		kit.Button(kit.Primary, kit.ButtonMd, "", t.T("create"), submit).Disabled(pending.Get)
	})
}

// tokenField is a kit.Field with a link at the end of its label.
func (v *view) tokenField(token *ui.Signal[string], problem func() string) {
	t := v.e.T
	invalid := func() bool { return problem() != "" }
	ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
		var label ui.Element
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Row().Style(s.Gap(kit.Space0_5)).Children(func() {
				label = kit.Label(t.T("credentialToken"))
				label.Style(s.When(invalid, s.TextColor(kit.Danger)))
				kit.Text("*", kit.TextSm, kit.LineSm, kit.Danger).AccessHidden(true)
			})
			kit.Link(t.T("credentialTokenGenerate"), func() {
				if err := v.h.OpenURL(githubTokenURL); err != nil {
					v.failure(err.Error())
				}
			}).Style(s.FontSize(kit.TextXS), s.FontWeight(s.Regular))
		})
		in := kit.Input(token, true).Password(true).Placeholder(t.T("credentialTokenPlaceholder"))
		in.LabelledBy(label).Invalid(invalid)
		in.Style(s.When(invalid, s.Shadow(s.BoxShadow{Spread: 1, Color: kit.Danger})))
		ui.Show(invalid, func() {
			message := ui.Text(t.T("validationCredentialTokenRequired")).
				Style(s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.TextColor(kit.Danger), s.PaddingX(kit.Space1))
			in.ErrorMessage(message)
		})
	})
}
