package skillimport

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

// openURL opens address in the browser and tells a failure, which React drops.
func openURL(e *page.Env, address, failed string) {
	ui.Current().OpenURLThen(address, func(err error) {
		if err != nil {
			title := failed
			if title == "" {
				title = reason(err)
			}
			e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: title})
		}
	})
}

// credentialDialog is CreateCredentialDialog.
type credentialDialog struct {
	e                  *page.Env
	open               *ui.Signal[bool]
	name, token        *ui.Signal[string]
	submitted, pending *ui.Signal[bool]
	created            func(id string)
}

func newCredentialDialog(e *page.Env, created func(id string)) *credentialDialog {
	return &credentialDialog{
		e: e, created: created, open: ui.NewSignal(false), name: ui.NewSignal(""), token: ui.NewSignal(""),
		submitted: ui.NewSignal(false), pending: ui.NewSignal(false),
	}
}

func (d *credentialDialog) show(defaultName string) {
	d.name.Set(defaultName)
	d.token.Set("")
	d.submitted.Set(false)
	d.open.Set(true)
}

func (d *credentialDialog) missing(value *ui.Signal[string], message string) func() string {
	return func() string {
		if d.submitted.Get() && strings.TrimSpace(value.Get()) == "" {
			return message
		}
		return ""
	}
}

func (d *credentialDialog) submit() {
	e := d.e
	if d.pending.Peek() {
		return
	}
	d.submitted.Set(true)
	body := api.CreateCredentialRequest{Name: strings.TrimSpace(d.name.Peek()), Token: strings.TrimSpace(d.token.Peek())}
	if body.Name == "" || body.Token == "" {
		return
	}
	d.pending.Set(true)
	async(e, func(ctx context.Context) (api.CredentialResponse, error) {
		return e.API.CreateCredential(ctx, body)
	}, func(created api.CredentialResponse, err error) {
		d.pending.Set(false)
		if err != nil {
			// A refusal may quote what was sent, and the token is never shown.
			message := strings.ReplaceAll(reason(err), body.Token, "***")
			if message == "" {
				message = e.T.T("credentialCreateError")
			}
			e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: message})
			return
		}
		e.Queries.CredentialsChanged()
		d.token.Set("")
		if !d.open.Peek() {
			return // cancelled: the credential exists, but nothing is bound
		}
		d.open.Set(false)
		d.created(created.ID)
	})
}

func (d *credentialDialog) view() {
	t := d.e.T
	nameError := d.missing(d.name, t.T("validationCredentialNameRequired"))
	tokenError := d.missing(d.token, t.T("validationCredentialTokenRequired"))
	kit.Modal(d.open, kit.ModalOptions{Title: t.T("createCredential"), Close: t.T("menu.close")}, func() {
		form := kit.Form(func() {
			kit.Field(t.T("credentialName"), kit.FieldOptions{Required: true, Error: nameError}, func() ui.Element {
				return kit.Input(d.name, true).Placeholder(t.T("credentialNamePlaceholder")).Element
			})
			d.tokenField(tokenError)
		}, d.submit)
		form.Style(s.Padding(kit.Space2, kit.Space1), s.Gap(kit.Space6))
	}, func() {
		kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { d.open.Set(false) })
		kit.Button(kit.Primary, kit.ButtonMd, "", t.T("create"), d.submit).Disabled(d.pending.Get)
	})
}

// tokenField is a kit.Field with a link at the end of its label.
func (d *credentialDialog) tokenField(problem func() string) {
	t := d.e.T
	invalid := func() bool { return problem() != "" }
	ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
		var label ui.Element
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Row().Style(s.Gap(kit.Space0_5)).Children(func() {
				label = kit.Label(t.T("credentialToken"))
				label.Style(s.When(invalid, s.TextColor(kit.Danger)))
				kit.Text("*", kit.TextSm, kit.LineSm, kit.Danger).AccessHidden(true)
			})
			kit.Link(t.T("credentialTokenGenerate"), func() { openURL(d.e, githubTokenURL, "") }).
				Style(s.FontSize(kit.TextXS), s.FontWeight(s.Regular))
		})
		in := kit.Input(d.token, true).Password(true).Placeholder(t.T("credentialTokenPlaceholder"))
		in.LabelledBy(label).Invalid(invalid)
		in.Style(s.When(invalid, s.Shadow(s.BoxShadow{Spread: 1, Color: kit.Danger})))
		ui.DynamicOn(problem, func(message string) {
			if message != "" {
				in.ErrorMessage(ui.Text(message).Style(s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.TextColor(kit.Danger), s.PaddingX(kit.Space1)))
			}
		})
	})
}

// credentialChoices is what a credential select offers, read anew whenever the
// component is made.
type credentialChoices struct {
	list  []api.CredentialResponse
	state string // "", "loading" or why it failed
}

func (c credentialChoices) ids() []string {
	ids := make([]string, len(c.list))
	for i, credential := range c.list {
		ids[i] = credential.ID
	}
	return ids
}

func (c credentialChoices) name(id string) string {
	if i := slices.IndexFunc(c.list, func(r api.CredentialResponse) bool { return r.ID == id }); i >= 0 {
		return c.list[i].Name
	}
	return ""
}

// withCredentials makes body with the stored credentials, showing their loading
// and failure, which React shows as none stored.
func withCredentials(e *page.Env, body func(credentialChoices)) {
	credentials := page.Use(e, query.Credentials(e.API))
	ui.DynamicOn(func() string {
		st := credentials.State()
		switch {
		case st.HasData:
			c := credentialChoices{list: st.Data}
			var key strings.Builder
			for _, r := range c.list {
				key.WriteString(r.ID + "\x00" + r.Name + "\x00")
			}
			return "ok\x00" + key.String()
		case st.Err != nil:
			return "failed\x00" + reason(st.Err)
		}
		return "loading"
	}, func(key string) {
		kind, detail, _ := strings.Cut(key, "\x00")
		switch kind {
		case "ok":
			body(credentialChoices{list: credentials.Observer.State().Data})
		case "failed":
			page.LoadError(e, detail, credentials.Refetch)
		default:
			ui.Row().Style(s.Justify(s.Center), s.Padding(kit.Space2)).Children(func() { kit.Spinner(16) })
		}
	})
}

// BindingOptions describe a CredentialBindingDialog.
type BindingOptions struct {
	// BindingSource is the source the credential is bound to, as the lock
	// names it.
	BindingSource string
	// DefaultHost is the host of the source's address: a credential of that
	// name is preselected, and a new one is offered it. "" reads it from
	// BindingSource.
	DefaultHost string
	// OnBound runs after the binding was stored; may be nil.
	OnBound func()
}

func hostOf(source string) string {
	if u, err := url.Parse(source); err == nil {
		return u.Host
	}
	return ""
}

// CredentialBindingDialog is SourceCredentialBindingDialog, shown while open is
// true.
func CredentialBindingDialog(e *page.Env, open *ui.Signal[bool], o BindingOptions) {
	if o.DefaultHost == "" {
		o.DefaultHost = hostOf(o.BindingSource)
	}
	ui.DynamicOn(open.Get, func(shown bool) {
		if shown {
			bindingDialog(e, open, o)
		}
	})
}

func bindingDialog(e *page.Env, open *ui.Signal[bool], o BindingOptions) {
	t := e.T
	picked := ui.NewSignal("")
	pending := ui.NewSignal(false)
	bindings := page.Use(e, query.SourceBindings(e.API))
	credentials := page.Use(e, query.Credentials(e.API))

	// active is the pick, or else what is bound already, or else the credential
	// named after the host.
	active := func() string {
		if id := picked.Get(); id != "" {
			return id
		}
		for _, b := range bindings.State().Data {
			if b.Source == o.BindingSource && b.CredentialID != nil {
				return *b.CredentialID
			}
		}
		for _, c := range credentials.State().Data {
			if o.DefaultHost != "" && c.Name == o.DefaultHost {
				return c.ID
			}
		}
		return ""
	}
	bind := func(id string) {
		if id == "" || pending.Peek() {
			return
		}
		pending.Set(true)
		async(e, func(ctx context.Context) (api.SourceCredentialBindingResponse, error) {
			return e.API.BindSource(ctx, api.SourceCredentialBindingRequest{Source: o.BindingSource, CredentialID: &id})
		}, func(_ api.SourceCredentialBindingResponse, err error) {
			pending.Set(false)
			if err != nil {
				e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: t.T("sourceCredentialBindingError"), Description: reason(err)})
				return
			}
			e.Queries.CredentialsChanged()
			e.Queries.SourcesChanged()
			e.Toast(kit.ToastOptions{Status: kit.StatusSuccess, Title: t.T("sourceCredentialBound")})
			open.Set(false)
			if o.OnBound != nil {
				o.OnBound()
			}
		})
	}
	create := newCredentialDialog(e, func(id string) {
		picked.Set(id)
		bind(id)
	})
	// A press outside or Escape must not drop a binding in flight.
	ui.Watch(open.Get, func(shown, _ bool) {
		if !shown && pending.Peek() {
			open.Set(true)
		}
	})

	kit.Modal(open, kit.ModalOptions{Title: t.T("bindCredentialToSource"), Width: 448, Close: t.T("menu.close")}, func() {
		ui.Column().Style(s.Padding(kit.Space2, kit.Space1), s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
				kit.Label(t.T("source"))
				ui.Box().Style(s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary), s.Padding(kit.Space1_5, kit.Space2), s.Align(s.Stretch)).Children(func() {
					kit.Line(redact(o.BindingSource), kit.TextXS, kit.LineXS, kit.Muted).Style(s.Font("monospace"))
				})
			})
			withCredentials(e, func(c credentialChoices) {
				if len(c.list) == 0 {
					ui.Box().Style(
						s.Radius(kit.RadiusSm), s.BorderWidth(1), s.BorderColor(kit.Border), s.Background(kit.SurfaceSecondary),
						s.Padding(kit.Space2, kit.Space3), s.Align(s.Stretch),
					).Children(func() { kit.Text(t.T("noCredentialsAvailable"), kit.TextSm, kit.LineSm, kit.Muted) })
					return
				}
				// The select writes into shown, which follows the default until
				// the user picks.
				shown := ui.NewSignal("")
				ui.Watch(active, func(id, _ string) { shown.Set(id) })
				ui.Watch(shown.Get, func(id, _ string) {
					if id != "" && id != active() {
						picked.Set(id)
					}
				})
				kit.Field(t.T("selectCredential"), kit.FieldOptions{Disabled: pending.Get}, func() ui.Element {
					return kit.SelectBox(shown, c.ids(), kit.SelectOptions{Secondary: true, Name: c.name})
				})
			})
		})
	}, func() {
		kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) }).Disabled(pending.Get)
		kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("createCredentialAndBind"), func() { create.show(o.DefaultHost) }).Disabled(pending.Get)
		kit.Button(kit.Primary, kit.ButtonMd, "", t.T("bind"), func() { bind(active()) }).
			Disabled(func() bool { return active() == "" || pending.Get() })
	})
	create.view()
}
