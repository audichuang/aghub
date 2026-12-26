package inference

// ProviderForm of inference-providers.tsx.

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

var (
	latinName      = regexp.MustCompile("^[a-z]+$")
	providerExists = regexp.MustCompile("(?i)provider already exists:\\s*(.+)")
)

// noPreset is the select's value without a preset.
const noPreset = "__none__"

var formats = []struct {
	id                 api.InferenceProviderFormatDto
	label, description string
}{
	{api.InferenceProviderFormatDtoAnthropic, "inferenceFormatAnthropic", "inferenceFormatAnthropicDescription"},
	{api.InferenceProviderFormatDtoOpenaiCompletions, "inferenceFormatOpenAiCompletions", "inferenceFormatOpenAiCompletionsDescription"},
	{api.InferenceProviderFormatDtoOpenaiResponses, "inferenceFormatOpenAiResponses", "inferenceFormatOpenAiResponsesDescription"},
}

// formValues are what a submit sends.
type formValues struct {
	name, latin, format, base, key string
	preset                         *string
	models                         []string
}

// syncTarget is a provider of a coding agent that reads from an inference one.
type syncTarget struct{ agent, id string }

type form struct {
	v        *view
	provider *api.InferenceProviderResponse // nil for a new one

	name, latin, format, base, key *ui.Signal[string]
	preset                         *ui.Signal[string]
	models                         *models
	// taken is the server's word that the latin name exists, failure what else
	// went wrong with the last save.
	taken, failure *ui.Signal[string]
	// checkLatin is set once a name has been suggested, submitted once the form
	// has been sent: errors show from then on.
	checkLatin, submitted, saving, asking, showKey *ui.Signal[bool]

	latinEdited bool
	left        *bool
	scroll      *ui.ScrollState
}

func (v *view) form(provider *api.InferenceProviderResponse) {
	f := &form{
		v: v, provider: provider,
		name: ui.NewSignal(""), latin: ui.NewSignal(""), format: ui.NewSignal(string(api.InferenceProviderFormatDtoOpenaiResponses)),
		base: ui.NewSignal(""), key: ui.NewSignal(""), preset: ui.NewSignal(noPreset),
		taken: ui.NewSignal(""), failure: ui.NewSignal(""),
		checkLatin: ui.NewSignal(false), submitted: ui.NewSignal(false), saving: ui.NewSignal(false),
		asking: ui.NewSignal(false), showKey: ui.NewSignal(false),
		left: gone(), scroll: ui.NewScrollState(),
	}
	names := []string(nil)
	if provider != nil {
		f.name.Set(provider.DisplayName)
		f.latin.Set(provider.LatinName)
		f.format.Set(string(provider.Format))
		f.base.Set(provider.APIBaseURL)
		if provider.Preset != nil {
			f.preset.Set(*provider.Preset)
		}
		names = provider.Models
	}
	f.models = newModels(names)
	f.draw()
}

func (f *form) create() bool { return f.provider == nil }

// chosenPreset is the preset in the select, false without one.
func (f *form) chosenPreset() (api.InferenceProviderPresetResponse, bool) {
	id := f.preset.Get()
	list := f.v.presets.State().Data
	i := slices.IndexFunc(list, func(p api.InferenceProviderPresetResponse) bool { return p.ID == id })
	if i < 0 {
		return api.InferenceProviderPresetResponse{}, false
	}
	return list[i], true
}

func (f *form) apply(preset api.InferenceProviderPresetResponse) {
	f.name.Set(preset.Name)
	f.suggest(preset.ID)
	f.base.Set(preset.APIBaseURL)
	f.format.Set(string(preset.Format))
	list := make([]*model, len(preset.Models))
	for i, name := range preset.Models {
		list[i] = newModel(name, true)
	}
	f.models.set(list)
}

// suggest fills the latin name from a name, until the user has typed one.
func (f *form) suggest(from string) {
	if f.latinEdited || !f.create() {
		return
	}
	f.latin.Set(latinSuggestion(from))
	f.taken.Set("")
	f.checkLatin.Set(true)
}

func (f *form) duplicate(id string) string {
	return f.v.e.T.T("validationProviderLatinNameDuplicate", "providerId", id, "exampleId", id+"custom")
}

func (f *form) nameError() string {
	if f.submitted.Get() && strings.TrimSpace(f.name.Get()) == "" {
		return f.v.e.T.T("validationProviderNameRequired")
	}
	return ""
}

func (f *form) latinError() string {
	if taken := f.taken.Get(); taken != "" {
		return taken
	}
	id := strings.TrimSpace(f.latin.Get())
	if !f.create() || !f.submitted.Get() && !f.checkLatin.Get() {
		return ""
	}
	switch {
	case id == "":
		return f.v.e.T.T("validationProviderLatinNameRequired")
	case !latinName.MatchString(id):
		return f.v.e.T.T("validationProviderLatinNameInvalid")
	}
	if _, ok := f.v.find(id); ok {
		return f.duplicate(id)
	}
	return ""
}

func (f *form) baseError() string {
	if f.submitted.Get() && strings.TrimSpace(f.base.Get()) == "" {
		return f.v.e.T.T("validationProviderApiBaseUrlRequired")
	}
	return ""
}

func (f *form) keyError() string {
	if f.create() && f.submitted.Get() && strings.TrimSpace(f.key.Get()) == "" {
		return f.v.e.T.T("validationProviderApiKeyRequired")
	}
	return ""
}

func (f *form) modelsError() string {
	if !f.submitted.Get() {
		return ""
	}
	return f.v.modelsProblem(f.models)
}

func (f *form) values() formValues {
	v := formValues{
		name: strings.TrimSpace(f.name.Peek()), latin: strings.TrimSpace(f.latin.Peek()), format: f.format.Peek(),
		base: strings.TrimSpace(f.base.Peek()), key: strings.TrimSpace(f.key.Peek()), models: f.models.chosen(),
	}
	if id := f.preset.Peek(); id != noPreset {
		v.preset = &id
	}
	return v
}

func (f *form) submit() {
	if f.saving.Peek() {
		return
	}
	f.submitted.Set(true)
	if f.nameError()+f.latinError()+f.baseError()+f.keyError()+f.modelsError() != "" {
		return
	}
	if !f.create() {
		f.asking.Set(true)
		return
	}
	f.save(f.values(), false)
}

// backed are the coding agents' providers that read from the inference
// provider of id.
func (f *form) backed(ctx context.Context, id string) ([]syncTarget, error) {
	var (
		wg           sync.WaitGroup
		openCode     []api.AgentProviderResponse
		codex        api.CodexProviderStateResponse
		claude       api.ClaudeProviderStateResponse
		e1, e2, e3   error
		client, list = f.v.e.API, []syncTarget(nil)
	)
	wg.Go(func() { openCode, e1 = client.ListAgentProviders(ctx, "opencode") })
	wg.Go(func() { codex, e2 = client.CodexState(ctx) })
	wg.Go(func() { claude, e3 = client.ClaudeState(ctx) })
	wg.Wait()
	if err := errors.Join(e1, e2, e3); err != nil {
		return nil, err
	}
	add := func(agent string, providers []api.AgentProviderResponse) {
		for _, p := range providers {
			if p.SourceProviderID != nil && *p.SourceProviderID == id ||
				p.MatchedInferenceProvider != nil && p.MatchedInferenceProvider.ID == id {
				list = append(list, syncTarget{agent, p.ID})
			}
		}
	}
	add("opencode", openCode)
	add("codex", codex.Providers)
	add("claude", claude.Providers)
	return list, nil
}

// syncAll syncs every target and returns how many did not.
func (f *form) syncAll(ctx context.Context, targets []syncTarget) int {
	var wg sync.WaitGroup
	errs := make([]error, len(targets))
	for i, t := range targets {
		wg.Go(func() { _, errs[i] = f.v.e.API.SyncAgentProvider(ctx, t.agent, t.id) })
	}
	wg.Wait()
	return len(slices.DeleteFunc(errs, func(err error) bool { return err == nil }))
}

// save sends the form, syncing the coding agents' providers after an edit when
// asked to.
func (f *form) save(values formValues, syncAgents bool) {
	v, t := f.v, f.v.e.T
	f.saving.Set(true)
	f.failure.Set("")
	f.taken.Set("")
	list := &values.models
	format := api.InferenceProviderFormatDto(values.format)
	go func() {
		ctx := context.Background()
		var (
			saved   api.InferenceProviderResponse
			targets []syncTarget
			failed  int
			err     error
		)
		if f.create() {
			saved, err = v.e.API.CreateProvider(ctx, api.CreateInferenceProviderRequest{
				LatinName: values.latin, DisplayName: values.name, Format: format, APIBaseURL: values.base,
				Preset: values.preset, APIKey: values.key, Models: list,
			})
		} else {
			if syncAgents {
				targets, err = f.backed(ctx, f.provider.ID)
			}
			if err == nil {
				body := api.UpdateInferenceProviderRequest{DisplayName: &values.name, Format: &format, APIBaseURL: &values.base, Models: list}
				if values.key != "" {
					body.APIKey = &values.key
				}
				saved, err = v.e.API.UpdateProvider(ctx, f.provider.LatinName, body)
			}
		}
		if err == nil {
			if len(targets) > 0 {
				failed = f.syncAll(ctx, targets)
				for _, agent := range []string{"opencode", "codex", "claude"} {
					v.e.Queries.AgentProviderChanged(agent)
				}
			}
			v.reread()
		}
		v.e.Post(func() {
			f.saving.Set(false)
			f.asking.Set(false)
			if err != nil {
				f.rejected(redact(err.Error(), values.key))
				return
			}
			switch {
			case f.create():
				v.success(t.T("inferenceProviderCreated"))
			case failed > 0:
				v.danger(t.T("inferenceProviderAgentSyncPartialError", "count", failed, "total", len(targets)))
			case len(targets) > 0:
				v.success(t.T("inferenceProviderUpdatedAndAgentSynced", "count", len(targets)))
			default:
				v.success(t.T("inferenceProviderUpdated"))
			}
			// Elsewhere by now, the user is not taken from there.
			if !*f.left {
				v.show(saved.LatinName)
			}
		})
	}()
}

func (f *form) rejected(message string) {
	if m := providerExists.FindStringSubmatch(message); m != nil {
		message = f.duplicate(strings.TrimSpace(m[1]))
		if f.create() {
			f.taken.Set(message)
			return
		}
	}
	if *f.left {
		f.v.danger(message)
		return
	}
	f.failure.Set(message)
	f.scroll.ScrollTo(0, 0)
}

func (f *form) cancel() { f.v.panel.Set(panel{kind: detailPanel}) }

func (f *form) draw() {
	t := f.v.e.T
	ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).TrackScroll(f.scroll).Children(func() {
		ui.Column().Style(s.Padding(kit.Space6), s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			kit.DynamicOn(f.failure.Get, func(message string) {
				if message != "" {
					kit.Notice(kit.NoticeOptions{Status: kit.StatusDanger, Description: message}).Label(message)
				}
			})
			if f.create() {
				f.presetCard()
			}
			title := t.T("editInferenceProvider")
			if f.create() {
				title = t.T("createInferenceProvider")
			}
			kit.Card().Children(func() {
				kit.CardHeader(func() { kit.CardTitle(title) })
				f.fields()
			})
		})
	})
	f.syncPrompt()
}

func (f *form) presetCard() {
	v, t := f.v, f.v.e.T
	applied := noPreset
	ui.Watch(f.preset.Get, func(id, _ string) {
		if id == applied {
			return
		}
		applied = id
		if preset, ok := f.chosenPreset(); ok {
			f.apply(preset)
		}
	})
	find := func(id string) (api.InferenceProviderPresetResponse, bool) {
		for _, p := range v.presets.State().Data {
			if p.ID == id {
				return p, true
			}
		}
		return api.InferenceProviderPresetResponse{}, false
	}
	// For the bodies, which the select makes anew: name is also the trigger's
	// binding, which must go on following the list.
	shown := func(id string) (p api.InferenceProviderPresetResponse, ok bool) {
		ui.Untrack(func() bool { p, ok = find(id); return ok })
		return p, ok
	}
	matching := func(query string) []string {
		ids := []string{noPreset}
		name := one(1, func(p api.InferenceProviderPresetResponse) string { return p.Name })
		for _, p := range fuse(query, v.presets.State().Data, .3, name) {
			ids = append(ids, p.ID)
		}
		return ids
	}
	name := func(id string) string {
		if p, ok := find(id); ok {
			return p.Name
		}
		return t.T("providerPresetsNone")
	}
	kit.Card().Children(func() {
		kit.CardHeader(func() {
			kit.CardTitle(t.T("providerPresetsTitle"))
			kit.CardDescription(t.T("providerPresetsDescription"))
		})
		kit.SelectBox(f.preset, []string{noPreset}, kit.SelectOptions{
			Secondary: true, Name: name,
			Value: func(id string) {
				ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.MinWidth(s.Px(0))).Children(func() {
					p, ok := shown(id)
					if !ok {
						kit.Line(t.T("providerPresetsNone"), kit.TextSm, kit.LineSm, kit.Muted)
						return
					}
					v.presetMark(p.Logo)
					kit.Line(p.Name, kit.TextSm, kit.LineSm, kit.Foreground)
				})
			},
			Content: func(id string) {
				p, ok := shown(id)
				if !ok {
					kit.Line(t.T("providerPresetsNone"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.Grow(1))
					return
				}
				ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space3), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.MinWidth(s.Px(0)), s.Grow(1), s.Basis(s.Px(0))).Children(func() {
						v.presetMark(p.Logo)
						ui.Column().Style(s.Gap(kit.Space0_5), s.MinWidth(s.Px(0)), s.Grow(1), s.Basis(s.Px(0))).Children(func() {
							kit.Line(p.Name, kit.TextSm, kit.LineSm, kit.Foreground)
							if p.Description != nil && *p.Description != "" {
								kit.Line(*p.Description, kit.TextXS, kit.LineXS, kit.Muted)
							}
						})
					})
					kit.Text(v.formatLabel(p.Format), kit.TextXS, kit.LineXS, kit.Muted).Style(s.NoShrink(true))
				})
			},
			Search: &kit.SelectSearch{
				Label: t.T("searchProviderPresets"), Placeholder: t.T("searchProviderPresetsPlaceholder"),
				Match: matching,
				Note: func(query string) string {
					if len(matching(query)) == 1 {
						return t.T("noProviderPresetsMatch")
					}
					return ""
				},
				Loading: func() string {
					if v.presets.State().Loading() {
						return t.T("providerPresetsLoading")
					}
					return ""
				},
			},
		}).Label(t.T("providerPresetsTitle"))
		// A list that could not be read is not an empty one.
		v.failed(func() error { return v.presets.State().Err }, v.presets.Refetch)
	})
}

type fieldOptions struct {
	label, help string
	required    bool
	// trailing sits at the far end of the label's line.
	trailing func()
	problem  func() string
}

// field is a labelled control with the help and the error of the app's form
// fields; kit.Field has no room beside its label.
func field(o fieldOptions, control func() ui.Element) {
	ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
		var name ui.Element
		invalid := func() bool { return o.problem != nil && o.problem() != "" }
		ui.Row().Style(s.Justify(s.SpaceBetween), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			line := ui.Row().Style(s.Gap(kit.Space1), s.Align(s.Center))
			if o.help != "" {
				// The mark sits on a text baseline in React, which makes the line 21px.
				line.Style(s.PaddingBottom(1))
			}
			line.Children(func() {
				name = kit.Label(o.label)
				name.Style(s.When(invalid, s.TextColor(kit.Danger)))
				if o.help != "" {
					helpMark(o.help)
				}
				if o.required {
					kit.Text("*", kit.TextSm, kit.LineSm, kit.Danger)
				}
			})
			if o.trailing != nil {
				o.trailing()
			}
		})
		el := control()
		el.LabelledBy(name)
		if o.problem == nil {
			return
		}
		el.Invalid(invalid)
		ui.Show(invalid, func() {
			message := ui.Text(o.problem).Style(
				s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.TextColor(kit.Danger), s.PaddingX(kit.Space1),
			)
			el.ErrorMessage(message)
		})
	})
}

func (f *form) input(value *ui.Signal[string], placeholder string, problem func() string, changed func()) ui.Element {
	in := kit.Input(value, true)
	in.Placeholder(placeholder)
	in.Style(s.When(func() bool { return problem() != "" }, s.Shadow(kit.InvalidShadow)))
	if changed != nil {
		in.OnChange(changed)
	}
	return in.Element
}

// openWebsite opens a preset's homepage, which the server has from
// elsewhere: only a web address is handed to the system.
func (f *form) openWebsite(c *ui.Context, homepage string) {
	u, err := url.Parse(homepage)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" {
		f.v.danger(homepage)
		return
	}
	c.OpenURLThen(homepage, func(err error) {
		if err != nil {
			f.v.danger(err.Error())
		}
	})
}

func (f *form) fields() {
	v, t := f.v, f.v.e.T
	c := ui.Current()
	var search *ui.TextInputElement
	submit := func() {
		// Enter in the models' search field searches; it saves nothing.
		if search == nil || !search.Focused() {
			f.submit()
		}
	}
	kit.Form(func() {
		ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Stretch)).Children(func() {
			field(fieldOptions{label: t.T("providerDisplayName"), help: t.T("providerDisplayNameHelp"), required: true, problem: f.nameError}, func() ui.Element {
				return f.input(f.name, t.T("providerNamePlaceholder"), f.nameError, func() { f.suggest(f.name.Peek()) })
			})
			if f.create() {
				field(fieldOptions{label: t.T("providerLatinName"), help: t.T("providerLatinNameHelp"), required: true, problem: f.latinError}, func() ui.Element {
					return f.input(f.latin, t.T("providerLatinNamePlaceholder"), f.latinError, func() {
						f.latinEdited = true
						f.taken.Set("")
					})
				})
			}
			field(fieldOptions{label: t.T("providerApiBaseUrl"), help: t.T("providerApiBaseUrlHelp"), required: true, problem: f.baseError}, func() ui.Element {
				return f.input(f.base, t.T("providerApiBaseUrlPlaceholder"), f.baseError, nil)
			})
			if f.create() {
				f.formatField()
			}
			f.keyField(c)
			search = v.editor(f.models,
				func() []string { p, _ := f.chosenPreset(); return p.Models },
				func() bool { _, ok := f.chosenPreset(); return ok },
				f.modelsError)
		})
		ui.Row().Style(
			s.Position(s.Sticky), s.Bottom(kit.Space6), s.Gap(kit.Space2), s.Justify(s.End), s.PaddingY(kit.Space3), s.Background(kit.Surface),
		).Children(func() {
			kit.Button(kit.Tertiary, kit.ButtonMd, "", t.T("cancel"), f.cancel).Disabled(f.saving.Get)
			label := t.T("save")
			if f.create() {
				label = t.T("create")
			}
			pendingButton(label, f.saving.Get, submit)
		})
	}, submit)
}

func (f *form) formatField() {
	v, t := f.v, f.v.e.T
	ids := make([]string, len(formats))
	for i, o := range formats {
		ids[i] = string(o.id)
	}
	option := func(id string) (label, description string) {
		for _, o := range formats {
			if string(o.id) == id {
				return t.T(o.label), t.T(o.description) //keys: inferenceFormatAnthropic inferenceFormatOpenAiCompletions inferenceFormatOpenAiResponses inferenceFormatAnthropicDescription inferenceFormatOpenAiCompletionsDescription inferenceFormatOpenAiResponsesDescription
			}
		}
		return "", ""
	}
	// The select sets the format itself, so what it was is kept to tell a
	// choice against the preset's from the preset's own.
	last := f.format.Peek()
	ui.Watch(f.format.Get, func(id, _ string) {
		changed := id != last
		last = id
		if !changed || f.preset.Peek() == noPreset {
			return
		}
		if p, ok := f.chosenPreset(); !ok || string(p.Format) != id {
			v.e.Toast(kit.ToastOptions{Status: kit.StatusWarning, Title: t.T("providerPresetFormatChanged")})
		}
	})
	field(fieldOptions{label: t.T("providerFormat")}, func() ui.Element {
		return twoLineSelect(f.format, ids, option)
	})
}

func (f *form) keyField(c *ui.Context) {
	t := f.v.e.T
	placeholder := t.T("providerApiKeyEditPlaceholder")
	if f.create() {
		placeholder = t.T("providerApiKeyPlaceholder")
	}
	homepage := func() string {
		if p, ok := f.chosenPreset(); ok && p.Homepage != nil {
			return *p.Homepage
		}
		return ""
	}
	trailing := func() {
		ui.Show(func() bool { return homepage() != "" }, func() {
			link := ui.ButtonBase().Role(ui.RoleLink).Label(t.T("providerGetApiKey")).Style(s.Cursor(s.CursorPointer))
			link.OnClick(func() { f.openWebsite(c, homepage()) })
			link.Children(func() {
				kit.Text(t.T("providerGetApiKey"), kit.TextXS, kit.LineXS, kit.Accent)
			})
		})
	}
	// Required when new, and without the asterisk, as in the app.
	field(fieldOptions{label: t.T("providerApiKey"), trailing: trailing, problem: f.keyError}, func() ui.Element {
		group, in := kit.InputGroup(f.key, func() {
			kit.DynamicOn(f.showKey.Get, func(shown bool) {
				label, icon := t.T("revealProviderApiKey"), "Eye"
				if shown {
					label, icon = t.T("hideProviderApiKey"), "EyeSlash"
				}
				iconButton(button{icon: icon, label: label, click: func() { f.showKey.Set(!shown) }})
			})
		})
		in.Placeholder(placeholder)
		in.Password(func() bool { return !f.showKey.Get() })
		group.Invalid(func() bool { return f.keyError() != "" })
		return in.Element
	})
}

// syncPrompt asks, before an edit is saved, whether the coding agents'
// providers should follow. kit.AlertDialog has two buttons; this one has three.
func (f *form) syncPrompt() {
	t := f.v.e.T
	cancel := func() {
		if !f.saving.Peek() {
			f.asking.Set(false)
		}
	}
	ui.Show(f.asking.Get, func() {
		ui.Overlay(func() {
			back := ui.Column().Style(
				s.Position(s.Absolute), s.Insets(0), s.Align(s.Center), s.Justify(s.Center), s.Background(kit.Backdrop),
			).Modal()
			back.Children(func() {
				title := t.T("confirmInferenceProviderAgentSyncTitle")
				box := ui.Column().Role(ui.RoleAlertDialog).Label(title).TabStop(false).FocusRing(false).Style(
					s.Width(460), s.Padding(kit.Space6), s.Radius(kit.RadiusCard), s.Background(kit.Overlay),
					s.Shadow(kit.OverlayShadow), s.Align(s.Stretch),
				)
				box.Children(func() {
					kit.CloseButton(t.T("menu.close"), cancel).Style(s.Position(s.Absolute), s.Top(kit.Space4), s.Right(kit.Space4))
					ui.Text(title).Role(ui.RoleHeading).Level(2).Style(
						s.FontSize(kit.TextBase), s.FixedLineHeight(kit.LineBase), s.FontWeight(s.Medium), s.TextColor(kit.Foreground),
						s.PaddingRight(32),
					)
					ui.Column().Style(s.Gap(kit.Space2), s.Padding(kit.Space2+3, 0, 3, 0), s.Align(s.Stretch)).Children(func() { // the 3px kit.AlertDialog keeps too
						kit.Text(t.T("confirmInferenceProviderAgentSyncBody"), kit.TextSm, kit.LineSm, kit.Muted)
						kit.Text(t.T("confirmInferenceProviderAgentSyncManualHint"), kit.TextSm, kit.LineSm, kit.Muted)
					})
					ui.Row().Style(s.PaddingTop(kit.Space5), s.Gap(kit.Space2), s.Justify(s.End), s.Align(s.Center)).Children(func() {
						kit.Button(kit.Tertiary, kit.ButtonMd, "", t.T("cancel"), cancel).Disabled(f.saving.Get)
						kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("saveWithoutAgentSync"), func() {
							if !f.saving.Peek() {
								f.save(f.values(), false)
							}
						}).Disabled(f.saving.Get)
						pendingButton(t.T("saveAndSyncAgentProviders"), f.saving.Get, func() {
							f.save(f.values(), true)
						})
					})
				})
			})
		})
	})
}
