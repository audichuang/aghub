package inference

// pages/inference-providers/{claude,codex,opencode}-panel.tsx and
// provider-row.tsx.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"encoding/json/v2"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// reveal shows a file in the file manager; a test takes its place.
var reveal = mygo.Shell.RevealItem

// agentKind is what differs between the three panels.
type agentKind struct {
	id, title string
	config    []string // the file under the home folder
	refresh   string
	add       string
	// format is the only one the agent takes, "" for any.
	format  api.InferenceProviderFormatDto
	none    string // no inference provider to add from
	added   string
	deleted string
	synced  string
}

var agentKinds = map[string]agentKind{
	"claude": {
		id: "claude", title: "Claude Code", config: []string{".claude", "settings.json"},
		refresh: "refreshClaudeProviders", add: "createClaudeProvider", format: api.InferenceProviderFormatDtoAnthropic,
		none: "noInferenceProvidersForClaude", added: "claudeProviderUpdated", deleted: "claudeProviderDeleted",
		synced: "claudeProviderSynced",
	},
	"codex": {
		id: "codex", title: "Codex", config: []string{".codex", "config.toml"},
		refresh: "refreshCodexProviders", add: "createCodexProvider", format: api.InferenceProviderFormatDtoOpenaiResponses,
		none: "noInferenceProvidersForCodex", added: "codexProviderUpdated", deleted: "codexProviderDeleted",
		synced: "codexProviderSynced",
	},
	"opencode": {
		id: "opencode", title: "OpenCode", config: []string{".config", "opencode", "opencode.json"},
		refresh: "refreshOpenCodeProviders", add: "createOpenCodeProvider",
		none: "noInferenceProvidersForOpenCode", added: "openCodeProviderCreated", deleted: "openCodeProviderDeleted",
		synced: "openCodeProviderSynced",
	},
}

//keys: refreshClaudeProviders refreshCodexProviders refreshOpenCodeProviders createClaudeProvider createCodexProvider createOpenCodeProvider noInferenceProvidersForClaude noInferenceProvidersForCodex noInferenceProvidersForOpenCode claudeProviderUpdated codexProviderUpdated openCodeProviderCreated claudeProviderDeleted codexProviderDeleted openCodeProviderDeleted claudeProviderSynced codexProviderSynced openCodeProviderSynced deleteClaudeProvider deleteCodexProvider deleteOpenCodeProvider deleteClaudeProviderConfirm deleteCodexProviderConfirm deleteOpenCodeProviderConfirm syncClaudeProvider syncCodexProvider syncOpenCodeProvider syncClaudeProviderFromInferenceProvider syncCodexProviderFromInferenceProvider syncOpenCodeProviderFromInferenceProvider

// agentData is what a panel shows.
type agentData struct {
	providers []api.AgentProviderResponse
	// active is the id of the provider in use, and profile the Codex profile
	// a choice is written to.
	active, profile string
	loaded          bool
	err             error
}

type agentView struct {
	v    *view
	kind agentKind
	data func() agentData
	// What is running: the id it is running for, "" for nothing.
	syncing, selecting, deleting *ui.Signal[string]
	clearing                     *ui.Signal[bool]
	// target is the provider whose delete or edit is asked about.
	target   *ui.Signal[api.AgentProviderResponse]
	removing *ui.Signal[bool]
	adding   *ui.Signal[bool]
	editing  *ui.Signal[bool]
}

func (v *view) agentPanel(agent string) {
	a := &agentView{
		v: v, kind: agentKinds[agent],
		syncing: ui.NewSignal(""), selecting: ui.NewSignal(""), deleting: ui.NewSignal(""), clearing: ui.NewSignal(false),
		target:   ui.NewSignalFunc[api.AgentProviderResponse](api.AgentProviderResponse{}, nil),
		removing: ui.NewSignal(false), adding: ui.NewSignal(false), editing: ui.NewSignal(false),
	}
	var fetching func() bool
	var refetch func()
	switch agent {
	case "claude":
		q := page.Use(v.e, query.ClaudeState(v.e.API))
		a.data = func() agentData {
			st := q.State()
			d := agentData{loaded: st.HasData, err: st.Err, active: "official_login"}
			if id := st.Data.ActiveProviderID; id != "" {
				d.active = id
			}
			for _, p := range st.Data.Providers {
				if p.Source != api.AgentProviderSourceDtoBuiltIn {
					d.providers = append(d.providers, p)
				}
			}
			return d
		}
		fetching, refetch = func() bool { return q.State().Fetching }, q.Refetch
	case "codex":
		q := page.Use(v.e, query.CodexState(v.e.API))
		a.data = func() agentData {
			st := q.State()
			d := agentData{loaded: st.HasData, err: st.Err, active: "openai"}
			profiles := st.Data.Profiles
			i := slices.IndexFunc(profiles, func(p api.CodexProfileResponse) bool { return p.IsActive })
			if i < 0 && len(profiles) > 0 {
				i = 0
			}
			if i >= 0 {
				d.profile = profiles[i].ID
				if id := profiles[i].SelectedProviderID; id != "" {
					d.active = id
				}
			}
			for _, p := range st.Data.Providers {
				if p.ID != "openai" {
					d.providers = append(d.providers, p)
				}
			}
			return d
		}
		fetching, refetch = func() bool { return q.State().Fetching }, q.Refetch
	default:
		q := page.Use(v.e, query.AgentProviders(v.e.API, "opencode"))
		a.data = func() agentData {
			st := q.State()
			return agentData{providers: st.Data, loaded: st.HasData, err: st.Err}
		}
		fetching, refetch = func() bool { return q.State().Fetching }, q.Refetch
	}
	a.draw(fetching, refetch)
}

func (a *agentView) revealConfig() {
	v := a.v
	fallback := v.e.T.T("showConfigFolderFailed")
	home, err := os.UserHomeDir()
	if err != nil {
		v.danger(fallback)
		return
	}
	path := filepath.Join(append([]string{home}, a.kind.config...)...)
	go func() {
		if err := reveal(path); err != nil {
			v.danger(err.Error())
		}
	}()
}

// run does a write, then marks what it changed stale and tells done.
func (a *agentView) run(do func(ctx context.Context) error, changed func(), done string, after func(err error)) {
	v := a.v
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := do(ctx)
		if err == nil {
			changed()
		}
		v.e.Post(func() {
			after(err)
			if err == nil {
				v.success(done)
			}
		})
	}()
}

// act runs a row's action, one of its kind at a time; a failure is a toast.
func (a *agentView) act(busy *ui.Signal[string], id string, do func(ctx context.Context) error, changed func(), done string) {
	if busy.Peek() != "" {
		return
	}
	busy.Set(id)
	a.run(do, changed, done, func(err error) {
		busy.Set("")
		if err != nil {
			a.v.danger(err.Error())
		}
	})
}

func (a *agentView) changed() { a.v.e.Queries.AgentProviderChanged(a.kind.id) }

func (a *agentView) draw(fetching func() bool, refetch func()) {
	t, k := a.v.e.T, a.kind
	scroller(func() {
		kit.Card().Children(func() {
			ui.Row().Style(s.Justify(s.SpaceBetween), s.Gap(kit.Space3), s.Align(s.Start)).Children(func() {
				ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space3), s.Align(s.Center)).Children(func() {
					page.AgentIcon(k.id, k.title, page.IconXS, false)
					kit.Line(k.title, kit.TextXl, kit.LineXl, kit.Foreground).Style(s.FontWeight(s.Semibold)).Role(ui.RoleHeading).Level(2)
				})
				ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					iconButton(button{icon: "FolderOpen", label: t.T("showConfigFolder"), tip: t.T("showConfigFolder"), click: a.revealConfig})
					iconButton(button{icon: "ArrowPath", label: t.T(k.refresh), tip: t.T("refresh"), turn: fetching, click: refetch}) //keys: refreshClaudeProviders refreshCodexProviders refreshOpenCodeProviders
					kit.Button(kit.Primary, kit.ButtonSm, "Plus", t.T("add"), func() { a.adding.Set(true) }).Label(t.T(k.add))        //keys: createClaudeProvider createCodexProvider createOpenCodeProvider
				})
			})
			a.content(refetch)
		})
	})
	a.addDialog()
	a.deleteDialog()
	a.editDialog()
}

func (a *agentView) content(refetch func()) {
	v, t := a.v, a.v.e.T
	type state struct {
		loaded    bool
		rows, why string
	}
	kit.DynamicOn(func() state {
		d := a.data()
		b, _ := json.Marshal([]any{d.providers, d.active, d.profile})
		return state{loaded: d.loaded, rows: string(b), why: errorKey(d.err)}
	}, func(st state) {
		d := a.data()
		if !d.loaded {
			if d.err == nil {
				ui.Row().Style(s.Justify(s.Center), s.PaddingY(32)).Children(func() { kit.Spinner(24) })
				return
			}
			// Not the official login or an empty list: neither is known.
			kit.ErrorState(kit.ErrorLabels{
				Title: t.T("errorBoundaryTitle"), Description: t.T("errorBoundaryDescription"),
				Retry: t.T("retry"), Details: t.T("errorBoundaryDetailsToggle"),
			}, d.err.Error(), refetch)
			return
		}
		ui.Column().Style(s.Align(s.Stretch)).Children(func() {
			if d.err != nil {
				v.failure(d.err, refetch)
			}
			switch a.kind.id {
			case "claude":
				a.claudeRows(d)
			case "codex":
				a.codexRows(d)
			default:
				a.openCodeRows(d)
			}
		})
	})
}

type row struct {
	title, description, help string
	active                   bool
	extras, actions          func()
	gap                      float32
}

func providerRow(r row) {
	if r.gap == 0 {
		r.gap = kit.Space1
	}
	box := ui.Row().Style(s.Padding(kit.Space3), s.Gap(kit.Space3), s.Radius(kit.Radius), s.Align(s.Center), s.NoShrink(true))
	if r.active {
		box.Style(s.Background(kit.SurfaceSecondary))
	}
	box.Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space1)).Children(func() {
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.MinWidth(s.Px(0))).Children(func() {
				kit.Icon("Server", kit.Space4, kit.Muted)
				kit.Line(r.title, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Shrink(1), s.MinWidth(s.Px(0)))
				if r.extras != nil {
					r.extras()
				}
			})
			if r.description != "" {
				ui.Row().Style(s.Gap(kit.Space1), s.Align(s.Center), s.MinWidth(s.Px(0))).Children(func() {
					kit.Text(r.description, kit.TextXS, kit.LineXS, kit.Muted)
					if r.help != "" {
						// React's mark sits on a text baseline, whose line is 4px taller.
						helpMark(r.help).Style(s.MarginBottom(kit.Space1))
					}
				})
			}
		})
		ui.Row().Style(s.Gap(r.gap), s.Align(s.Center), s.NoShrink(true)).Children(r.actions)
	})
}

// activeBadge is the chip of the provider in use.
func (a *agentView) activeBadge() {
	ui.Row().Style(s.Gap(kit.Space0_5), s.Align(s.Center), s.PaddingX(kit.Space1), s.NoShrink(true)).Children(func() {
		kit.Icon("CheckCircle", 14, kit.AccentSoftForeground)
		kit.Text(a.v.e.T.T("active"), kit.TextXS, kit.LineXS, kit.AccentSoftForeground).Style(s.FontWeight(s.Medium))
	})
}

func (a *agentView) syncButton(p api.AgentProviderResponse, label, tip string) {
	t := a.v.e.T
	iconButton(button{
		icon: "ArrowPath", label: label, tip: tip,
		pending: func() bool { return a.syncing.Get() == p.ID },
		click: func() {
			a.act(a.syncing, p.ID, func(ctx context.Context) error {
				_, err := a.v.e.API.SyncAgentProvider(ctx, a.kind.id, p.ID)
				return err
			}, a.changed, t.T(a.kind.synced)) //keys: claudeProviderSynced codexProviderSynced openCodeProviderSynced
		},
	})
}

func (a *agentView) deleteButton(p api.AgentProviderResponse, label, tip string, disabled bool) {
	iconButton(button{
		icon: "Trash", label: label, tip: tip, mark: kit.Muted, hover: kit.Danger,
		disabled: func() bool { return disabled },
		pending:  func() bool { return a.deleting.Get() == p.ID },
		click: func() {
			a.target.Set(p)
			a.removing.Set(true)
		},
	})
}

// playButton puts a provider in use. why is shown in place of "enable" when it
// cannot be.
func (a *agentView) playButton(label, why string, disabled bool, pending func() bool, click func()) {
	tip := label
	if why != "" {
		tip = why
	}
	iconButton(button{
		icon: "Play", label: label, tip: tip, pending: pending, click: click,
		disabled: func() bool { return disabled },
	})
}

// official is the row of the agent's own login, which putting in use clears
// the choice of.
func (a *agentView) official(title, description string, active bool, alreadyKey, clearedKey string) {
	t := a.v.e.T
	label := t.T("enable")
	if active {
		label = t.T(alreadyKey) //keys: claudeProviderAlreadyActive codexProviderAlreadyActive
	}
	var extras func()
	if active {
		extras = a.activeBadge
	}
	providerRow(row{title: title, description: description, active: active, extras: extras, actions: func() {
		a.playButton(label, "", active, a.clearing.Get, func() {
			if a.clearing.Peek() {
				return
			}
			a.clearing.Set(true)
			a.run(func(ctx context.Context) error { return a.v.e.API.ClearAgentState(ctx, a.kind.id) }, a.changed,
				t.T(clearedKey), func(err error) { //keys: claudeProviderCleared codexProviderCleared
					a.clearing.Set(false)
					if err != nil {
						a.v.danger(err.Error())
					}
				})
		})
	}})
}

func (a *agentView) matchedCount(p api.AgentProviderResponse, otherwise string) string {
	if m := p.MatchedInferenceProvider; m != nil {
		return a.v.e.T.T("agentProviderModelCount", "count", int(m.ModelCount))
	}
	return otherwise
}

func rowTitle(p api.AgentProviderResponse) string {
	if m := p.MatchedInferenceProvider; m != nil {
		return m.DisplayName
	}
	return p.Name
}

func (a *agentView) claudeRows(d agentData) {
	t := a.v.e.T
	a.official(t.T("claudeOfficial"), t.T("claudeOfficialDescription"), d.active == "official_login",
		"claudeProviderAlreadyActive", "claudeProviderCleared")
	for _, p := range d.providers {
		active := d.active == p.ID
		var extras func()
		if active {
			extras = a.activeBadge
		}
		providerRow(row{title: rowTitle(p), description: a.matchedCount(p, ""), active: active, extras: extras, actions: func() {
			if m := p.MatchedInferenceProvider; m != nil {
				a.syncButton(p, t.T("syncClaudeProvider"), t.T("syncClaudeProviderFromInferenceProvider", "name", m.DisplayName))
			}
			a.deleteButton(p, t.T("deleteClaudeProvider"), t.T("delete"), false)
			label := t.T("enable")
			if active {
				label = t.T("claudeProviderAlreadyActive")
			}
			a.playButton(label, "", active, func() bool { return a.selecting.Get() == p.ID }, func() {
				a.act(a.selecting, p.ID, func(ctx context.Context) error {
					_, err := a.v.e.API.UpdateClaudeProvider(ctx, p.ID, api.UpdateAgentProviderRequest{})
					return err
				}, a.v.e.Queries.ClaudeProviderUpdated, t.T("claudeProviderUpdated"))
			})
		}})
	}
}

func (a *agentView) codexRows(d agentData) {
	t := a.v.e.T
	a.official("OpenAI", t.T("codexLoginProviderInfo"), d.active == "openai", "codexProviderAlreadyActive", "codexProviderCleared")
	for _, p := range d.providers {
		active := d.active == p.ID
		external := p.Source == api.AgentProviderSourceDtoExternal
		var extras func()
		if active {
			extras = a.activeBadge
		}
		providerRow(row{title: rowTitle(p), description: a.matchedCount(p, t.T("codexConfigProvider")), active: active, extras: extras, actions: func() {
			if m := p.MatchedInferenceProvider; m != nil && !external {
				a.syncButton(p, t.T("syncCodexProvider"), t.T("syncCodexProviderFromInferenceProvider", "name", m.DisplayName))
			}
			label, tip := t.T("deleteCodexProvider"), t.T("delete")
			if external {
				label = t.T("codexProviderExternalTooltip")
				tip = label
			}
			a.deleteButton(p, label, tip, external)
			enable, why := t.T("enable"), ""
			if active {
				enable = t.T("codexProviderAlreadyActive")
			} else if d.profile == "" {
				why = t.T("codexNoProfiles")
			}
			a.playButton(enable, why, active || d.profile == "", func() bool { return a.selecting.Get() == p.ID }, func() {
				a.act(a.selecting, p.ID, func(ctx context.Context) error {
					_, err := a.v.e.API.UpdateCodexProfileProvider(ctx, d.profile, api.UpdateCodexProfileProviderRequest{ProviderID: p.ID})
					return err
				}, a.changed, t.T("codexProviderUpdated"))
			})
		}})
	}
}

func (a *agentView) openCodeRows(d agentData) {
	v, t := a.v, a.v.e.T
	if len(d.providers) == 0 {
		ui.Column().Style(s.Gap(kit.Space3), s.PaddingY(32), s.Align(s.Center)).Children(func() {
			kit.Text(t.T("noOpenCodeProviders"), kit.TextSm, kit.LineSm, kit.Muted)
			kit.Button(kit.Primary, kit.ButtonSm, "Plus", t.T("add"), func() { a.adding.Set(true) }).Label(t.T("createOpenCodeProvider"))
		})
		return
	}
	for _, p := range d.providers {
		matched := p.MatchedInferenceProvider
		help := ""
		if matched == nil {
			help = t.T("openCodeBuiltInProviderInfo")
		}
		var extras func()
		if p.ID != p.Name {
			extras = func() {
				ui.Box().Style(s.PaddingX(kit.Space2), s.PaddingY(kit.Space0_5), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary), s.NoShrink(true)).Children(func() {
					kit.Text(p.ID, kit.TextXS, kit.LineXS, kit.Muted)
				})
			}
		}
		providerRow(row{title: p.Name, description: a.matchedCount(p, t.T("openCodeBuiltInProvider")), help: help, extras: extras, gap: kit.Space2, actions: func() {
			if matched != nil {
				a.syncButton(p, t.T("syncOpenCodeProvider"), t.T("syncOpenCodeProviderFromInferenceProvider", "name", matched.DisplayName))
			}
			label := t.T("editOpenCodeProvider")
			if matched != nil {
				label = t.T("editInferenceProvider")
			}
			iconButton(button{icon: "Pencil", label: label, tip: t.T("edit"), click: func() {
				if matched != nil {
					v.edit(matched.LatinName)
					return
				}
				a.target.Set(p)
				a.editing.Set(true)
			}})
			a.deleteButton(p, t.T("deleteOpenCodeProvider"), t.T("delete"), false)
		}})
	}
}

func (a *agentView) deleteDialog() {
	v, t := a.v, a.v.e.T
	var title, confirm string
	switch a.kind.id {
	case "claude":
		title, confirm = "deleteClaudeProvider", "deleteClaudeProviderConfirm"
	case "codex":
		title, confirm = "deleteCodexProvider", "deleteCodexProviderConfirm"
	default:
		title, confirm = "deleteOpenCodeProvider", "deleteOpenCodeProviderConfirm"
	}
	kit.DynamicOn(func() string { return a.target.Get().Name }, func(name string) {
		kit.AlertDialog(a.removing, kit.AlertOptions{
			Title: t.T(title), Body: t.T(confirm, "name", name), //keys: deleteClaudeProvider deleteCodexProvider deleteOpenCodeProvider
			Width: 420, Danger: true, Cancel: t.T("cancel"), Confirm: t.T("delete"), Close: t.T("menu.close"),
			// Not Pending, which would put a spinner in place of the label.
			Disabled: func() bool { return a.deleting.Get() != "" },
			OnConfirm: func() {
				id := a.target.Peek().ID
				if a.deleting.Peek() != "" {
					return
				}
				a.deleting.Set(id)
				a.run(func(ctx context.Context) error { return v.e.API.DeleteAgentProvider(ctx, a.kind.id, id) }, a.changed,
					t.T(a.kind.deleted), func(err error) { //keys: claudeProviderDeleted codexProviderDeleted openCodeProviderDeleted
						a.deleting.Set("")
						if err != nil {
							v.danger(err.Error())
							return
						}
						a.removing.Set(false)
					})
			},
		})
	})
}

// dialogFooter is Cancel and a submit button, at the end of a Modal's form.
func (a *agentView) dialogFooter(open *ui.Signal[bool], label string, pending, disabled func() bool, submit func()) {
	t := a.v.e.T
	ui.Row().Style(s.PaddingTop(kit.Space1), s.Gap(kit.Space2), s.Justify(s.End), s.Align(s.Center)).Children(func() {
		kit.Button(kit.Tertiary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) }).Disabled(pending)
		b := pendingButton(label, pending, submit)
		if disabled != nil {
			b.Disabled(disabled)
		}
	})
}

// sources are the inference providers the agent can take.
func (a *agentView) sources() (out []api.InferenceProviderResponse) {
	for _, p := range a.v.list() {
		if a.kind.format == "" || p.Format == a.kind.format {
			out = append(out, p)
		}
	}
	return out
}

func (a *agentView) addDialog() {
	v, t := a.v, a.v.e.T
	selected, failure, pending := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal(false)
	// What a dialog was left with does not come back with the next one.
	ui.Watch(a.adding.Get, func(open, _ bool) {
		if open {
			selected.Set("")
			failure.Set("")
		}
	})
	// effective is the chosen provider, the first one until one is chosen.
	effective := func() string {
		list := a.sources()
		if slices.ContainsFunc(list, func(p api.InferenceProviderResponse) bool { return p.ID == selected.Get() }) {
			return selected.Get()
		}
		if len(list) > 0 {
			return list[0].ID
		}
		return ""
	}
	submit := func() {
		id := effective()
		if id == "" || pending.Peek() {
			return
		}
		pending.Set(true)
		failure.Set("")
		a.run(func(ctx context.Context) error {
			_, err := v.e.API.CreateAgentProvider(ctx, a.kind.id, api.CreateAgentProviderRequest{InferenceProviderID: id})
			return err
		}, a.changed, t.T(a.kind.added), func(err error) { //keys: claudeProviderUpdated codexProviderUpdated openCodeProviderCreated
			pending.Set(false)
			switch {
			case err == nil:
				a.adding.Set(false)
			case a.kind.id == "claude" || !a.adding.Peek():
				v.danger(err.Error())
			default:
				failure.Set(err.Error())
			}
		})
	}
	kit.Modal(a.adding, kit.ModalOptions{Title: t.T(a.kind.add), Width: 440, Close: t.T("menu.close")}, func() { //keys: createClaudeProvider createCodexProvider createOpenCodeProvider
		kit.Form(func() {
			dialogContent(func() {
				dangerNotice(failure)
				type state struct {
					unread, loading bool
					options         string
				}
				kit.DynamicOn(func() state {
					st := v.providers.State()
					var b strings.Builder
					for _, p := range a.sources() {
						b.WriteString(p.ID + "\x00" + p.DisplayName + "\x00" + p.APIBaseURL + "\x00")
					}
					return state{unread: !st.HasData, loading: !st.HasData && st.Fetching, options: b.String()}
				}, func(st state) {
					switch {
					case st.loading:
						ui.Row().Style(s.Justify(s.Center), s.PaddingY(kit.Space6)).Children(func() { kit.Spinner(24) })
					case st.unread:
						// Not "no providers": the list could not be read.
						v.failed(func() error { return v.providers.State().Err }, v.providers.Refetch)
					case st.options == "":
						kit.Notice(kit.NoticeOptions{Status: kit.StatusWarning, Description: t.T(a.kind.none)}).Label(t.T(a.kind.none)) //keys: noInferenceProvidersForClaude noInferenceProvidersForCodex noInferenceProvidersForOpenCode
					default:
						a.sourceSelect(selected, effective, pending.Get)
					}
				})
			})
			a.dialogFooter(a.adding, t.T("add"), pending.Get, func() bool { return effective() == "" }, submit)
		}, submit)
	}, nil)
}

// dialogContent is the body of a dialog's form, inset as Modal.Body is.
func dialogContent(body func()) {
	// React's p-4, less the 3px margin at the sides and what kit.Modal puts above.
	ui.Column().Style(s.Padding(kit.Space4-kit.Space2, 13, kit.Space4, 13), s.Gap(kit.Space4), s.Align(s.Stretch)).Children(body)
}

func dangerNotice(message *ui.Signal[string]) {
	kit.DynamicOn(message.Get, func(text string) {
		if text != "" {
			kit.Notice(kit.NoticeOptions{Status: kit.StatusDanger, Description: text}).Label(text)
		}
	})
}

func (a *agentView) sourceSelect(selected *ui.Signal[string], effective func() string, disabled func() bool) {
	t := a.v.e.T
	list := a.sources()
	find := func(id string) api.InferenceProviderResponse {
		if i := slices.IndexFunc(list, func(p api.InferenceProviderResponse) bool { return p.ID == id }); i >= 0 {
			return list[i]
		}
		return api.InferenceProviderResponse{}
	}
	ids := make([]string, len(list))
	for i, p := range list {
		ids[i] = p.ID
	}
	// The select shows the first provider until another is chosen.
	selected.Set(effective())
	kit.Field(t.T("selectInferenceProvider"), kit.FieldOptions{Disabled: disabled}, func() ui.Element {
		return twoLineSelect(selected, ids, func(id string) (string, string) {
			p := find(id)
			return p.DisplayName, p.APIBaseURL
		})
	})
}

func (a *agentView) editDialog() {
	v, t := a.v, a.v.e.T
	name, key := ui.NewSignal(""), ui.NewSignal("")
	failure, nameError, pending := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal(false)
	ui.Watch(a.editing.Get, func(open, _ bool) {
		if open {
			name.Set(a.target.Peek().Name)
		}
		// The typed key is not kept once the dialog closes.
		key.Set("")
		failure.Set("")
		nameError.Set("")
	})
	submit := func() {
		if pending.Peek() {
			return
		}
		p := a.target.Peek()
		next, secret := strings.TrimSpace(name.Peek()), strings.TrimSpace(key.Peek())
		if next == "" {
			nameError.Set(t.T("validationProviderNameRequired"))
			return
		}
		var body api.UpdateAgentProviderRequest
		if next != p.Name {
			body.Name = &next
		}
		if secret != "" {
			body.APIKey = &secret
		}
		pending.Set(true)
		failure.Set("")
		a.run(func(ctx context.Context) error {
			_, err := v.e.API.UpdateAgentProvider(ctx, "opencode", p.ID, body)
			return err
		}, a.changed, t.T("openCodeProviderUpdated"), func(err error) {
			pending.Set(false)
			switch {
			case err == nil:
				a.editing.Set(false)
			case !a.editing.Peek():
				v.danger(redact(err.Error(), secret))
			default:
				failure.Set(redact(err.Error(), secret))
			}
		})
	}
	kit.Modal(a.editing, kit.ModalOptions{Title: t.T("editOpenCodeProvider"), Width: 440, Close: t.T("menu.close")}, func() {
		kit.Form(func() {
			dialogContent(func() {
				dangerNotice(failure)
				kit.Field(t.T("providerName"), kit.FieldOptions{Required: true, Error: nameError.Get}, func() ui.Element {
					in := kit.Input(name, true)
					in.Placeholder(t.T("providerNamePlaceholder"))
					in.OnChange(func() { nameError.Set("") })
					return in.Element
				})
				kit.Field(t.T("providerApiKey"), kit.FieldOptions{}, func() ui.Element {
					in := kit.Input(key, true)
					in.Password(true)
					in.Placeholder(t.T("providerApiKeyEditPlaceholder"))
					return in.Element
				})
			})
			a.dialogFooter(a.editing, t.T("save"), pending.Get, nil, submit)
		}, submit)
	}, nil)
}
