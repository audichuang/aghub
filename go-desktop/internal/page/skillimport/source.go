package skillimport

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// SourceRow is one row of the source list, the one the detail is about.
type SourceRow struct {
	Source, SourceURL, SourceType string
	IsPrivate                     bool
	// Scope is "global" or "project", with the root and name of the latter.
	Scope                    string
	ProjectRoot, ProjectName string
}

// SourceOptions describe a SourceDetail.
type SourceOptions struct {
	Row SourceRow
	// OnImport opens the git panel on Row.SourceURL.
	OnImport func()
}

type sourceView struct {
	e          *page.Env
	o          SourceOptions
	coordinate string
	root       string // "" in the global scope

	expanded                     *ui.Signal[string]
	picked                       *ui.Signal[[]string] // paths chosen to install
	updating, deleting           *ui.Signal[[]string]
	applyingAll, cleaningAll     *ui.Signal[bool]
	cleaned                      *ui.Signal[int]
	installing                   *ui.Signal[string] // "all", a path, or ""
	renaming                     *ui.Signal[string]
	pruning, confirming, binding *ui.Signal[bool]
	currentOpen, uncheckableOpen *ui.Signal[bool]
	pending                      *pendingInstall
	diff                         *page.Query[api.SourceDiffResponse]
	coverage                     *page.Query[[]api.AgentSkillCoverageDto]
}

func stringsSignal() *ui.Signal[[]string] {
	return ui.NewSignalFunc([]string(nil), slices.Equal[[]string])
}

// SourceDetail is source-detail.tsx. Make it anew for another row.
func SourceDetail(e *page.Env, o SourceOptions) {
	v := &sourceView{
		e: e, o: o, coordinate: logic.SourceCoordinate(o.Row.Source, o.Row.SourceURL),
		expanded: ui.NewSignal(""), picked: stringsSignal(), updating: stringsSignal(), deleting: stringsSignal(),
		applyingAll: ui.NewSignal(false), cleaningAll: ui.NewSignal(false), cleaned: ui.NewSignal(0),
		installing: ui.NewSignal(""), renaming: ui.NewSignal(""),
		pruning: ui.NewSignal(false), confirming: ui.NewSignal(false), binding: ui.NewSignal(false),
		currentOpen: ui.NewSignal(false), uncheckableOpen: ui.NewSignal(true),
	}
	if o.Row.Scope == "project" {
		v.root = o.Row.ProjectRoot
	}
	v.diff = page.Use(e, query.SourceDiff(e.API, v.coordinate, o.Row.Scope, v.root, ""))
	v.coverage = page.Use(e, query.SkillCoverage(e.API, o.Row.Scope, v.root))

	ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		v.header()
		v.body()
	})
	v.confirmDialog()
	CredentialBindingDialog(e, v.binding, BindingOptions{BindingSource: v.coordinate, OnBound: e.Queries.SourcesChanged})
}

func (v *sourceView) checking() bool {
	st := v.diff.State()
	return st.Fetching || !st.HasData && st.Err == nil
}

func (v *sourceView) header() {
	t := v.e.T
	row := v.o.Row
	ui.Row().Style(
		s.Gap(kit.Space3), s.Align(s.Start), s.Justify(s.SpaceBetween), s.Padding(kit.Space4),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Border), s.NoShrink(true),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
				icon := "GlobeAlt"
				if row.SourceType == "local" {
					icon = "Folder"
				}
				kit.Icon(icon, 20, kit.Muted)
				kit.Line(redact(row.Source), kit.TextLg, kit.LineLg, kit.Foreground).Role(ui.RoleHeading).Level(1).
					Style(s.FontWeight(s.Semibold), s.Shrink(1), s.MinWidth(s.Px(0)))
				if row.IsPrivate {
					kit.Icon("LockClosed", 14, kit.Muted).Label(t.T("privateRepo"))
				}
				scope := t.T("scopeGlobal")
				if row.Scope == "project" {
					scope = t.T("scopeProject") + " · " + row.ProjectName
				}
				kit.StatusChip(scope, kit.StatusDefault, kit.ChipSecondary)
			})
			kit.Line(redact(row.SourceURL), kit.TextXS, kit.LineXS, kit.Muted).Style(s.MarginTop(kit.Space1), s.Font("monospace"))
			v.accessNote()
		})
		kit.Button(kit.Primary, kit.ButtonMd, "ArrowDownTray", t.T("importFromThisSource"), v.o.OnImport)
	})
}

// accessNote says how the source was read when not with a credential.
func (v *sourceView) accessNote() {
	t := v.e.T
	kit.DynamicOn(func() string {
		st := v.diff.State()
		d := st.Data
		anonymous := d.UsedCredential != nil && !*d.UsedCredential
		if v.o.Row.SourceType != "github" || st.Fetching || st.Err != nil || !st.HasData || d.NeedsCredential || !anonymous && d.FetchFallback == nil {
			return ""
		}
		switch {
		case d.FetchFallback != nil && *d.FetchFallback == "rateLimited" && anonymous:
			return t.T("sourceFetchFallback")
		case d.FetchFallback != nil:
			return t.T("sourceFetchFallbackNeutral")
		}
		return t.T("sourceAccessAnonymous")
	}, func(note string) {
		if note == "" {
			return
		}
		ui.Row().Style(s.Wrap(true), s.Gap(kit.Space1), s.Align(s.Center), s.MarginTop(kit.Space2)).Role(ui.RoleStatus).Children(func() {
			kit.Text(note, kit.TextXS, kit.LineXS, kit.Muted).Style(s.Shrink(1))
			// Not kit.Link, whose underline is HeroUI's: thicker, and lower.
			ui.ButtonBase().Label(t.T("sourceAccessConfigure")).OnClick(func() { v.binding.Set(true) }).
				Style(s.AlignSelf(s.Start), s.Radius(kit.RadiusSm), s.Cursor(s.CursorPointer)).
				Children(func() {
					kit.Text(t.T("sourceAccessConfigure"), kit.TextXS, kit.LineXS, kit.Accent).
						Style(s.Underline(true), s.UnderlineOffset(1), s.DecorationThickness(1))
				})
		})
	})
}

// diffKey tells the states of the body apart.
type diffKey struct {
	checking bool
	failed   string
	at       time.Time
}

func (v *sourceView) body() {
	ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Padding(kit.Space4), s.Gap(kit.Space6), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			kit.DynamicOn(func() diffKey {
				st := v.diff.State()
				k := diffKey{checking: v.checking(), at: st.UpdatedAt}
				if st.Err != nil {
					k.failed = reason(st.Err)
				}
				return k
			}, v.state)
		})
	})
}

func (v *sourceView) state(k diffKey) {
	t := v.e.T
	if k.checking {
		v.spinner()
		return
	}
	st := v.diff.Observer.State()
	if k.failed != "" {
		// React shows a failed read as a source with nothing in it.
		loadError(v.e, k.failed, v.diff.Refetch)
		var failed *api.HTTPError
		if errors.As(st.Err, &failed) && len(failed.Blocked) > 0 {
			v.zipWays(failed.Blocked[0])
		}
		if !st.HasData {
			return
		}
	}
	data := st.Data
	switch {
	case data.NeedsCredential:
		kit.Notice(kit.NoticeOptions{
			Status: kit.StatusWarning, Title: t.T("needsCredential"), Description: t.T("needsCredentialHint"),
			Action: func() {
				kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("credentialBind"), func() { v.binding.Set(true) })
			},
		})
	case data.UncheckableReason != nil:
		kit.Notice(kit.NoticeOptions{
			Status: kit.StatusWarning, Title: t.T("sourceUncheckable"),
			Description: t.T("sourceUncheckableHint", "reason", said(*data.UncheckableReason)),
		})
	default:
		v.skills(data)
	}
}

// spinner counts the seconds of a long check, so that it reads as working.
func (v *sourceView) spinner() {
	seconds := ui.NewSignal(0)
	c := ui.Current()
	var cancel func()
	var tick func()
	tick = func() {
		seconds.Set(seconds.Peek() + 1)
		cancel = c.After(time.Second, tick)
	}
	cancel = c.After(time.Second, tick)
	ui.OnCleanup(func() { cancel() })
	ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Center), s.PaddingY(48)).Children(func() {
		kit.Spinner(32)
		ui.Text(func() string {
			text := v.e.T.T("checkingSource")
			if n := seconds.Get(); n >= 2 {
				text += " " + strconv.Itoa(n) + "s"
			}
			return text
		}).Style(s.FontSize(kit.TextSm), s.FixedLineHeight(kit.LineSm), s.TextColor(kit.Muted))
	})
}

// states are the rows of a diff by what can be done about them.
type states struct {
	outdated, missing, renamed, removed, deprecated, auth, unchecked, current []api.SourceSkillDiff
}

func sortStates(skills []api.SourceSkillDiff) states {
	var g states
	for _, skill := range skills {
		switch skill.State {
		case api.SourceSkillStateDtoNotInstalled:
			g.missing = append(g.missing, skill)
		case api.SourceSkillStateDtoInstalledOutdated:
			g.outdated = append(g.outdated, skill)
		case api.SourceSkillStateDtoRenamed:
			g.renamed = append(g.renamed, skill)
		case api.SourceSkillStateDtoRemoved:
			g.removed = append(g.removed, skill)
		case api.SourceSkillStateDtoDeprecated:
			if len(skill.InstalledPaths) > 0 {
				g.deprecated = append(g.deprecated, skill)
			}
		case api.SourceSkillStateDtoInstalledCurrent:
			g.current = append(g.current, skill)
		case api.SourceSkillStateDtoUncheckable:
			if skill.Reason != nil && *skill.Reason == "auth" {
				g.auth = append(g.auth, skill)
			} else {
				g.unchecked = append(g.unchecked, skill)
			}
		}
	}
	return g
}

func (g states) needsAction() int {
	return len(g.outdated) + len(g.missing) + len(g.renamed) + len(g.removed) + len(g.deprecated) + len(g.auth)
}

func (v *sourceView) skills(data api.SourceDiffResponse) {
	t := v.e.T
	g := sortStates(data.Skills)
	v.summary(g)
	v.orphans(len(data.Skills) > 0)
	if g.needsAction() > 0 {
		v.needsAction(data, g)
	}
	gitRef := ""
	if data.GitRef != nil {
		gitRef = *data.GitRef
	}
	if len(g.unchecked) > 0 {
		v.section(v.uncheckableOpen, t.T("summaryUnchecked", "count", len(g.unchecked)), "ExclamationTriangle", kit.Muted, true, g.unchecked, gitRef)
	}
	if len(g.current) > 0 {
		v.section(v.currentOpen, t.T("sourceStateCurrent"), "CheckCircle", kit.Success, false, g.current, gitRef)
	}
	if g.needsAction() == 0 && len(g.unchecked) == 0 && len(g.current) > 0 {
		ui.Row().Style(
			s.Gap(kit.Space2), s.Align(s.Center), s.Padding(kit.Space3, kit.Space4), s.Radius(kit.Radius),
			s.BorderWidth(1), s.BorderColor(kit.Success.Alpha(.3)), s.Background(kit.Success.Alpha(.05)),
		).Children(func() {
			kit.Icon("CheckCircle", 16, kit.Success)
			kit.Text(t.T("sourceAllLatest"), kit.TextSm, kit.LineSm, kit.Success)
		})
	}
}

func (v *sourceView) summary(g states) {
	t := v.e.T
	var chips []string
	if n := len(g.outdated); n > 0 {
		chips = append(chips, t.T("summaryUpdatable", "count", n))
	}
	if n := len(g.missing); n > 0 {
		chips = append(chips, t.T("summaryInstallable", "count", n))
	}
	if n := len(g.renamed); n > 0 {
		chips = append(chips, t.T("summaryRenamed", "count", n))
	}
	if n := len(g.auth) + len(g.unchecked); n > 0 {
		chips = append(chips, t.T("summaryUnchecked", "count", n))
	}
	if n := len(g.current); n > 0 {
		chips = append(chips, t.T("summaryLatest", "count", n))
	}
	ui.Row().Style(s.Wrap(true), s.Gap(kit.Space2), s.Padding(10, kit.Space4), s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary)).Children(func() {
		for _, chip := range chips {
			kit.StatusChip(chip, kit.StatusDefault, kit.ChipSecondary)
		}
	})
}

// section is SkillSection: rows under a heading that folds them.
func (v *sourceView) section(open *ui.Signal[bool], title, icon string, color s.Color, muted bool, rows []api.SourceSkillDiff, gitRef string) {
	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
		head := ui.ButtonBase().Expanded(open.Get).OnClick(func() { open.Set(!open.Peek()) })
		head.Style(s.Gap(kit.Space2), s.Align(s.Center), s.AlignSelf(s.Start), s.Cursor(s.CursorPointer), s.Radius(kit.RadiusSm))
		head.Label(title).Children(func() {
			kit.DynamicOn(open.Get, func(open bool) {
				chevron := "ChevronRight"
				if open {
					chevron = "ChevronDownOutline"
				}
				kit.Icon(chevron, 16, kit.Muted)
			})
			kit.Icon(icon, 16, color)
			heading := kit.Foreground
			if muted {
				heading = kit.Muted
			}
			kit.Line(title, kit.TextSm, kit.LineSm, heading).Style(s.FontWeight(s.Semibold))
			kit.Line(strconv.Itoa(len(rows)), kit.TextXS, kit.LineXS, kit.Muted)
		})
		ui.Show(open.Get, func() {
			skillList(func() {
				for i, skill := range rows {
					sourceRow{skill: skill, expanded: v.expanded, muted: muted, first: i == 0}.draw(v, gitRef)
				}
			})
		})
	})
}

// small is the sections' h-7 text-xs button.
func small(variant kit.Variant, icon, label string, click func()) ui.Element {
	return kit.Button(variant, kit.ButtonXS, icon, label, click).Style(s.Height(28), s.PaddingX(kit.Space2), s.Gap(kit.Space2))
}

// mutedText is the plain button of source-detail.tsx, grey until hovered.
func mutedText(label string, click func()) ui.Element {
	b := ui.ButtonBase().Label(label).OnClick(click)
	b.Style(
		s.Height(28), s.PaddingX(kit.Space2), s.Align(s.Center), s.Radius(kit.RadiusSm), s.NoShrink(true),
		s.Cursor(s.CursorPointer), s.TextColor(kit.Muted), s.Hover(s.TextColor(kit.Foreground)), s.Disabled(s.Opacity(.5)),
	)
	b.Children(func() { ui.Text(label).Style(s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS)) })
	return b
}

// busySmall is small with a label that says what is running.
func busySmall(variant kit.Variant, icon string, label func() string, disabled func() bool, click func()) {
	kit.DynamicOn(label, func(text string) {
		small(variant, icon, text, click).Disabled(disabled)
	})
}

func (v *sourceView) needsAction(data api.SourceDiffResponse, g states) {
	t := v.e.T
	gitRef := ""
	if data.GitRef != nil {
		gitRef = *data.GitRef
	}
	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
		ui.Row().Style(s.Wrap(true), s.Gap(kit.Space2), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
				kit.Icon("ExclamationTriangle", 16, kit.Warning)
				kit.Line(t.T("sourceNeedsAction"), kit.TextSm, kit.LineSm, kit.Foreground).Role(ui.RoleHeading).Level(2).Style(s.FontWeight(s.Semibold))
				kit.Line(strconv.Itoa(g.needsAction()), kit.TextXS, kit.LineXS, kit.Muted)
			})
			ui.Row().Style(s.Wrap(true), s.Gap(kit.Space1), s.Align(s.Center), s.Justify(s.End)).Children(func() {
				v.sectionActions(data, g)
			})
		})
		skillList(func() {
			first := true
			draw := func(row sourceRow) {
				row.expanded, row.first = v.expanded, first
				first = false
				row.draw(v, gitRef)
			}
			for _, skill := range g.outdated {
				draw(sourceRow{skill: skill, action: func() { v.updateButton(skill) }})
			}
			for _, skill := range g.missing {
				draw(sourceRow{
					skill: skill, action: func() { v.installButton(data, skill) },
					selected: func() bool { return slices.Contains(v.picked.Get(), skill.SkillPath) },
					toggle:   func() { v.picked.Set(logic.ToggleSelection(v.picked.Peek(), skill.SkillPath)) },
					locked:   func() bool { return v.installing.Get() != "" },
				})
			}
			for _, skill := range g.renamed {
				draw(sourceRow{skill: skill, reasons: true, action: func() { v.renameButton(skill) }})
			}
			for _, skill := range slices.Concat(g.removed, g.deprecated) {
				draw(sourceRow{skill: skill, muted: true, reasons: true, action: func() { v.cleanButton(skill) }})
			}
			for _, skill := range g.auth {
				draw(sourceRow{skill: skill, muted: true, reasons: true, action: func() {
					small(kit.Secondary, "", t.T("credentialBind"), func() { v.binding.Set(true) })
				}})
			}
		})
	})
}

func (v *sourceView) sectionActions(data api.SourceDiffResponse, g states) {
	t := v.e.T
	if len(g.outdated) > 0 {
		busySmall(kit.Ghost, "ArrowPath", func() string {
			if v.applyingAll.Get() {
				return t.T("sourceUpdating")
			}
			return t.T("sourceUpdateAll")
		}, func() bool { return v.applyingAll.Get() || v.cleaningAll.Get() || len(v.updating.Get()) > 0 }, func() { v.updateAll(g.outdated) })
	}
	if len(g.missing) > 0 {
		all := logic.AllSkillPaths(g.missing)
		allPicked := func() bool { return len(logic.SelectedSkills(g.missing, v.picked.Get())) == len(g.missing) }
		busy := func() bool { return v.installing.Get() != "" }
		kit.DynamicOn(allPicked, func(every bool) {
			label := t.T("sourceSelectAll")
			if every {
				label = t.T("sourceClearSelection")
			}
			mutedText(label, func() {
				if every {
					v.picked.Set(nil)
				} else {
					v.picked.Set(all)
				}
			}).Disabled(busy)
		})
		busySmall(kit.Ghost, "ArrowDownTray", func() string {
			switch n := len(logic.SelectedSkills(g.missing, v.picked.Get())); {
			case v.installing.Get() == "all":
				return t.T("sourceInstalling")
			case n > 0:
				return t.T("sourceInstallSelected", "count", n)
			}
			return t.T("sourceInstallAll")
		}, func() bool { return busy() || v.coverage.State().Loading() }, func() {
			skills := logic.SelectedSkills(g.missing, v.picked.Peek())
			if len(skills) == 0 {
				skills = g.missing
			}
			v.requestInstall(data, skills)
		})
	}
	if len(g.removed) > 0 {
		busySmall(kit.Ghost, "Trash", func() string {
			if v.cleaningAll.Get() {
				return t.T("sourceRemovedCleaning") + " " + strconv.Itoa(v.cleaned.Get()) + "/" + strconv.Itoa(len(g.removed))
			}
			return t.T("sourceRemovedCleanAll")
		}, func() bool { return v.applyingAll.Get() || v.cleaningAll.Get() || len(v.deleting.Get()) > 0 }, func() { v.cleanAll(g.removed) })
	}
}

// zipWays offers the source's ZIP where its comparison could not be fetched.
func (v *sourceView) zipWays(b api.Blocked) {
	e := v.e
	e.Blocked(b, func(path string) {
		client, diff := e.API, v.diff
		async(e, func(ctx context.Context) (string, error) {
			return client.UseZIP(ctx, b, path)
		}, func(_ string, err error) {
			if err != nil {
				v.fail(reason(err), "")
				return
			}
			diff.Refetch()
		})
	})
}

// toast and fail are the two kinds of message the actions end with.
func (v *sourceView) toast(title string) {
	v.e.Toast(kit.ToastOptions{Status: kit.StatusSuccess, Title: title})
}

func (v *sourceView) fail(title, description string) {
	v.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: title, Description: description})
}

func (v *sourceView) updateButton(skill api.SourceSkillDiff) {
	t := v.e.T
	running := func() bool { return slices.Contains(v.updating.Get(), skill.Name) }
	busySmall(kit.Secondary, "ArrowPath", func() string {
		if running() {
			return t.T("sourceUpdating")
		}
		return t.T("sourceUpdateSkill")
	}, func() bool { return v.applyingAll.Get() || running() }, func() { v.update(skill) })
}

func (v *sourceView) update(skill api.SourceSkillDiff) { v.apply(skill, logic.Consent{}) }

func (v *sourceView) apply(skill api.SourceSkillDiff, c logic.Consent) {
	e, t := v.e, v.e.T
	yes := true
	body := api.ApplySkillUpdateRequest{Name: skill.Name, Scope: v.o.Row.Scope, ProjectRoot: projectRoot(v.root), Confirm: &yes,
		OverwriteEdits: c.Overwrite, AcceptFindings: c.Accept, Judged: c.Judged}
	v.updating.Set(append(slices.Clone(v.updating.Peek()), skill.Name))
	var via api.ZIPNote
	client := e.API
	async(e, func(ctx context.Context) (api.ApplySkillUpdateResponse, error) {
		header, err := logic.ForwardForSource(client, v.coordinate)
		if err != nil {
			return api.ApplySkillUpdateResponse{}, err
		}
		return client.ApplySkillUpdate(via.Context(ctx), body, header)
	}, func(res api.ApplySkillUpdateResponse, err error) {
		v.updating.Set(without(v.updating.Peek(), skill.Name))
		e.Queries.SkillFilesRewritten()
		e.Queries.SourcesChanged()
		switch {
		case err != nil:
			_, description := logic.DescribeRequestFailure(err)
			v.fail(t.T("skillUpdateApplyError"), said(description))
		case !res.Success && res.Code != nil && e.Resolve(skill.Name, *res.Code, res.Findings, res.Judged, c, func(c logic.Consent) { v.apply(skill, c) }):
		case !res.Success && res.Error != nil:
			v.fail(said(e.Why(deref(res.Code), *res.Error)), "")
		case !res.Success:
			v.fail(t.T("skillUpdateApplyError"), "")
		default:
			v.toast(page.ViaZIP(t, t.T("skillSyncedSuccessfully"), &via))
		}
	})
}

func without(list []string, value string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(v string) bool { return v == value })
}

func (v *sourceView) updateAll(skills []api.SourceSkillDiff) {
	e := v.e
	if v.applyingAll.Peek() || v.cleaningAll.Peek() {
		return
	}
	batch := logic.SourceUpdateBatch{Source: v.coordinate, Scope: v.o.Row.Scope, ProjectRoot: projectRoot(v.root)}
	for _, skill := range skills {
		batch.Names = append(batch.Names, skill.Name)
	}
	e.ApplyAll(page.UpdateRun{
		Client: e.API, Batches: []logic.SourceUpdateBatch{batch}, Shown: said,
		Busy: v.applyingAll.Set,
	})
}

func (v *sourceView) renameButton(skill api.SourceSkillDiff) {
	t := v.e.T
	busySmall(kit.Secondary, "ArrowPath", func() string {
		if v.renaming.Get() == skill.Name {
			return t.T("sourceRenamedAccepting")
		}
		return t.T("sourceRenamedAccept")
	}, func() bool { return skill.PreviousName == nil || v.renaming.Get() != "" }, func() { v.rename(skill) })
}

func (v *sourceView) rename(skill api.SourceSkillDiff) { v.accept(skill, logic.Consent{}) }

func (v *sourceView) accept(skill api.SourceSkillDiff, c logic.Consent) {
	e, t := v.e, v.e.T
	if skill.PreviousName == nil || v.renaming.Peek() != "" {
		return
	}
	yes := true
	body := api.AcceptRenameRequest{OldName: *skill.PreviousName, NewName: skill.Name, Scope: v.o.Row.Scope, ProjectRoot: projectRoot(v.root), Confirm: &yes,
		OverwriteEdits: c.Overwrite, AcceptFindings: c.Accept, Judged: c.Judged}
	v.renaming.Set(skill.Name)
	var via api.ZIPNote
	client := e.API
	async(e, func(ctx context.Context) (api.AcceptRenameResponse, error) {
		header, err := logic.ForwardForSource(client, v.coordinate)
		if err != nil {
			return api.AcceptRenameResponse{}, err
		}
		return client.AcceptSkillRename(via.Context(ctx), body, header)
	}, func(res api.AcceptRenameResponse, err error) {
		v.renaming.Set("")
		e.Queries.SkillFilesRewritten()
		e.Queries.SourcesChanged()
		switch {
		case err != nil:
			_, description := logic.DescribeRequestFailure(err)
			v.fail(t.T("skillUpdateApplyError"), said(description))
		case !res.Success && res.Code != nil && e.Resolve(body.OldName, *res.Code, res.Findings, res.Judged, c, func(c logic.Consent) { v.accept(skill, c) }):
		case !res.Success && res.Error != nil:
			v.fail(said(e.Why(deref(res.Code), *res.Error)), "")
		case !res.Success:
			v.fail(t.T("sourceRenamedAcceptFailed", "oldName", body.OldName), "")
		default:
			v.toast(page.ViaZIP(t, t.T("sourceRenamedAccepted", "oldName", body.OldName, "newName", body.NewName), &via))
		}
	})
}

func (v *sourceView) cleanButton(skill api.SourceSkillDiff) {
	t := v.e.T
	running := func() bool { return slices.Contains(v.deleting.Get(), skill.SkillPath) }
	busySmall(kit.Secondary, "Trash", func() string {
		if running() {
			return t.T("sourceRemovedCleaning")
		}
		return t.T("sourceRemovedCleanSkill")
	}, func() bool { return v.cleaningAll.Get() || running() }, func() { v.clean(skill) })
}

// installable are the agents whose skills can be changed in the row's scope.
func (v *sourceView) installable() []api.AgentInfo {
	return mutable(v.e.Agents().UsableInfo(), v.o.Row.Scope)
}

// deleteText words what logic.DeleteSkill answers with.
func (v *sourceView) deleteText(key string, values map[string]string) string {
	return v.e.T.T(key, "name", values["name"], "path", values["path"], "writtenScope", values["writtenScope"], "failedScope", values["failedScope"], "reason", values["reason"]) //keys: deleteSkillKeptGit deleteSkillRetryWithUnmanaged deleteSkillKeptSharedMaster deleteSkillPartial sourceRemovedCleanLockOnly failedToDeleteSkill
}

// deleteOne removes a skill its source dropped, "" when it is gone. It runs off
// the UI thread.
func (v *sourceView) deleteOne(ctx context.Context, agents []api.AgentInfo, name string) string {
	t := v.e.T
	if len(agents) == 0 {
		return t.T("sourceRemoveNoAgents")
	}
	res, err := logic.DeleteSkill(ctx, v.e.API, logic.DeleteSkillOptions{
		Name: name, Agent: agents[0].ID, Scope: v.o.Row.Scope, ProjectRoot: v.root,
		Intent: logic.DeleteIntent{Kind: "clean-lock"}, Text: v.deleteText,
	})
	switch {
	case err != nil:
		return t.T("sourceRemovedCleanFailed", "name", name) + " " + reason(err)
	case res.Verdict == "removed":
		return ""
	case res.Verdict == "lock-only":
		return t.T("sourceRemovedCleanLockOnly", "name", name)
	}
	failed := t.T("sourceRemovedCleanFailed", "name", name)
	// React drops the server's reason here.
	if res.Message != "" && res.Message != failed {
		failed += " " + said(res.Message)
	}
	return failed
}

func (v *sourceView) clean(skill api.SourceSkillDiff) {
	e := v.e
	agents := v.installable()
	v.deleting.Set(append(slices.Clone(v.deleting.Peek()), skill.SkillPath))
	async(e, func(ctx context.Context) (string, error) {
		return v.deleteOne(ctx, agents, skill.Name), nil
	}, func(problem string, _ error) {
		v.deleting.Set(without(v.deleting.Peek(), skill.SkillPath))
		// Also after a failure: the row may be gone already.
		e.Queries.EverySkillStale()
		if problem != "" {
			v.fail(problem, "")
			return
		}
		v.toast(e.T.T("sourceRemovedCleaned", "name", skill.Name))
	})
}

func (v *sourceView) cleanAll(skills []api.SourceSkillDiff) {
	e, t := v.e, v.e.T
	if v.applyingAll.Peek() || v.cleaningAll.Peek() || len(v.deleting.Peek()) > 0 {
		return
	}
	agents := v.installable()
	if len(agents) == 0 {
		v.fail(t.T("sourceRemoveNoAgents"), "")
		return
	}
	v.cleaningAll.Set(true)
	v.cleaned.Set(0)
	async(e, func(ctx context.Context) ([]logic.BulkFailedItem, error) {
		var failures []logic.BulkFailedItem
		for i, skill := range skills {
			if problem := v.deleteOne(ctx, agents, skill.Name); problem != "" {
				failures = append(failures, logic.BulkFailedItem{Name: skill.Name + ": " + problem})
			}
			e.Post(func() { v.cleaned.Set(i + 1) })
		}
		return failures, nil
	}, func(failures []logic.BulkFailedItem, _ error) {
		v.cleaningAll.Set(false)
		e.Queries.EverySkillStale()
		switch len(failures) {
		case 0:
			v.toast(t.T("sourceRemovedCleanedMany", "count", len(skills)))
		case 1:
			_, items := logic.BulkFailureItemsLabel(failures)
			v.fail(t.T("sourceRemovedCleanSomeFailedOne", "count", 1), items)
		default:
			_, items := logic.BulkFailureItemsLabel(failures)
			v.fail(t.T("sourceRemovedCleanSomeFailedMany", "count", len(failures)), items)
		}
	})
}

// orphans is the lock entries no install answers for, asked for once the diff
// is in. visible tells whether the diff has rows; without any, this is also
// the body's empty state.
func (v *sourceView) orphans(visible bool) {
	t := v.e.T
	preview := page.Use(v.e, query.PruneLockPreview(v.e.API, v.o.Row.Scope, v.root))
	type state struct {
		count    int
		fetching bool
		failed   string
	}
	kit.DynamicOn(func() state {
		st := preview.State()
		k := state{count: len(st.Data.Pruned), fetching: st.Fetching}
		switch {
		case st.Err != nil:
			k.failed = reason(st.Err)
		case st.Data.Error != nil:
			// The route answers 200 with its failure inside.
			k.failed = said(*st.Data.Error)
		}
		return k
	}, func(k state) {
		orphaned := func() {
			hint := t.T("sourceOrphanHintMany", "count", k.count)
			if k.count == 1 {
				hint = t.T("sourceOrphanHintOne", "count", k.count)
			}
			kit.Notice(kit.NoticeOptions{Status: kit.StatusWarning, Title: t.T("sourceOrphanTitle"), Description: hint, Action: func() {
				kit.DynamicOn(v.pruning.Get, func(pruning bool) {
					label := t.T("sourceCleanOrphans")
					if pruning {
						label = t.T("sourceCleaningOrphans")
					}
					kit.Button(kit.Secondary, kit.ButtonSm, "Trash", label, v.prune).Disabled(func() bool { return k.fetching || v.pruning.Get() })
				})
			}})
		}
		switch {
		case visible && k.count > 0:
			orphaned()
		case visible:
		case k.failed != "":
			kit.Notice(kit.NoticeOptions{
				Status: kit.StatusDanger, Title: t.T("sourcePrunePreviewErrorTitle"),
				Description: t.T("sourcePrunePreviewErrorHint") + "\n" + k.failed,
				Action:      func() { small(kit.Secondary, "", t.T("retry"), preview.Refetch) },
			})
		case k.count > 0:
			orphaned()
		default:
			hint := t.T("sourceEmptyDiffHint")
			if k.fetching {
				hint = t.T("sourceCheckingOrphans")
			}
			kit.Notice(kit.NoticeOptions{Status: kit.StatusWarning, Title: t.T("sourceEmptyDiffTitle"), Description: hint})
		}
	})
}

func (v *sourceView) prune() {
	e, t := v.e, v.e.T
	if v.pruning.Peek() {
		return
	}
	v.pruning.Set(true)
	yes := true
	body := api.PruneLockRequest{Scope: v.o.Row.Scope, ProjectRoot: projectRoot(v.root), Confirm: &yes}
	async(e, func(ctx context.Context) (api.PruneLockResponse, error) {
		return e.API.PruneSkillLock(ctx, body)
	}, func(res api.PruneLockResponse, err error) {
		v.pruning.Set(false)
		if err != nil {
			_, description := logic.DescribeRequestFailure(err)
			v.fail(t.T("sourcePruneFailed"), said(description))
			return
		}
		if res.Error != nil {
			v.fail(said(*res.Error), "")
			return
		}
		e.Queries.EverySkillStale()
		if len(res.Pruned) == 0 {
			v.toast(t.T("sourceOrphansCleanedZero"))
		} else {
			v.toast(t.T("sourceOrphansCleanedMany", "count", len(res.Pruned)))
		}
	})
}

// installPath is the folder of a skill as the scan names it.
func installPath(skill api.SourceSkillDiff) string {
	if skill.SkillPath == "SKILL.md" {
		return "."
	}
	return strings.TrimSuffix(skill.SkillPath, "/SKILL.md")
}

func (v *sourceView) installButton(data api.SourceDiffResponse, skill api.SourceSkillDiff) {
	t := v.e.T
	busySmall(kit.Secondary, "ArrowDownTray", func() string {
		if v.installing.Get() == skill.SkillPath {
			return t.T("sourceInstalling")
		}
		return t.T("sourceInstallSkill")
	}, func() bool { return v.installing.Get() != "" || v.coverage.State().Loading() }, func() {
		v.requestInstall(data, []api.SourceSkillDiff{skill})
	})
}

// pendingInstall is what the confirmation is about.
type pendingInstall struct {
	skills []api.SourceSkillDiff
	gitRef *string
	agents *ui.Signal[[]string]
}

func (v *sourceView) requestInstall(data api.SourceDiffResponse, skills []api.SourceSkillDiff) {
	v.pending = &pendingInstall{skills: skills, gitRef: data.GitRef, agents: stringsSignal()}
	v.confirming.Set(true)
}

func (v *sourceView) confirmDialog() {
	t := v.e.T
	kit.DynamicOn(v.confirming.Get, func(shown bool) {
		p := v.pending
		if !shown || p == nil {
			return
		}
		names := make([]string, len(p.skills))
		for i, skill := range p.skills {
			names[i] = skill.Name
		}
		confirm := func() {
			agents := slices.Clone(p.agents.Peek())
			if len(agents) == 0 {
				return
			}
			v.confirming.Set(false)
			v.install(p, agents)
		}
		kit.Modal(v.confirming, kit.ModalOptions{Title: t.T("sourceConfirmInstallTitle", "count", len(p.skills)), Width: 512, Close: t.T("menu.close")}, func() {
			ui.Column().Style(s.PaddingY(3), s.Gap(kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				kit.Text(strings.Join(names, ", "), kit.TextSm, kit.LineSm, kit.Muted)
				kit.Text(t.T("sourceInstallLinkTargetsTitle"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.FontWeight(s.Medium))
				withAgents(v.e, func([]api.AgentInfo) {
					withCoverage(v.e, v.coverage, func(found logic.Coverage) { v.groups(p, found) })
				})
			})
		}, func() {
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { v.confirming.Set(false) })
			kit.Button(kit.Primary, kit.ButtonMd, "", t.T("sourceConfirmInstallAction"), confirm).
				Disabled(func() bool { return len(p.agents.Get()) == 0 })
		})
	})
}

// groups is the two columns of check boxes, one for each directory written.
func (v *sourceView) groups(p *pendingInstall, coverage logic.Coverage) {
	t := v.e.T
	agents := v.installable()
	installable := make([]string, len(agents))
	for i, a := range agents {
		installable[i] = a.ID
	}
	groups := logic.GroupAgentsBySlot(installable, coverage)
	hint := t.T("sourceInstallLinkTargetsHint")
	if len(groups) > 0 {
		hint = t.T("sourceChooseAgents")
	}
	kit.Text(hint, kit.TextXS, kit.LineXS, kit.Muted)
	for pair := range slices.Chunk(groups, 2) {
		ui.Row().Style(s.Gap(kit.Space3), s.Align(s.Start)).Children(func() {
			for i := range 2 {
				ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0))).Children(func() {
					if i < len(pair) {
						v.groupBox(p, pair[i], agents)
					}
				})
			}
		})
	}
}

func (v *sourceView) groupBox(p *pendingInstall, group logic.SelectionGroup, agents []api.AgentInfo) {
	var names []string
	for _, id := range group.Members {
		if i := slices.IndexFunc(agents, func(a api.AgentInfo) bool { return a.ID == id }); i >= 0 {
			names = append(names, agents[i].DisplayName)
		}
	}
	label := strings.Join(names, " / ")
	on := func() bool {
		return !slices.ContainsFunc(group.Members, func(id string) bool { return !slices.Contains(p.agents.Get(), id) })
	}
	checked := ui.NewSignal(on())
	ui.Watch(checked.Get, func(now, _ bool) {
		if now != on() {
			p.agents.Set(logic.ToggleAgentGroup(p.agents.Peek(), group.Members))
		}
	})
	shared := ""
	if group.Shared {
		shared = v.e.T.T("sourceSharedAgentGroup")
	}
	kit.CheckboxNative(checked, label, shared)
}

// install scans the source again and installs from that scan, as the React app
// does.
func (v *sourceView) install(p *pendingInstall, agents []string) {
	e, t := v.e, v.e.T
	if len(p.skills) == 0 || v.installing.Peek() != "" {
		return
	}
	running := "all"
	if len(p.skills) == 1 {
		running = p.skills[0].SkillPath
	}
	v.installing.Set(running)
	address := v.o.Row.SourceURL
	var via api.ZIPNote
	client := e.API
	async(e, func(ctx context.Context) (api.GitInstallRequest, error) {
		req := api.GitInstallRequest{Agents: agents, Scope: v.o.Row.Scope, ProjectRoot: projectRoot(v.root)}
		header, err := logic.ForwardForSource(client, address)
		if err != nil {
			return req, err
		}
		scan, err := client.GitScan(via.Context(ctx), api.GitScanRequest{URL: address, Branch: p.gitRef}, header)
		if err != nil {
			return req, err
		}
		req.SessionID = scan.SessionID
		for _, skill := range p.skills {
			path := installPath(skill)
			if slices.Contains(req.SkillPaths, path) {
				continue
			}
			if !slices.ContainsFunc(scan.Skills, func(s api.GitScanSkillEntry) bool { return s.Path == path }) {
				return req, errMissing(t.T("sourceInstallFailed"))
			}
			req.SkillPaths = append(req.SkillPaths, path)
		}
		return req, nil
	}, func(req api.GitInstallRequest, err error) {
		if err != nil {
			v.installing.Set("")
			v.fail(reason(err), "")
			return
		}
		v.installScanned(req, &via)
	})
}

// installScanned sends what was picked out of a scan.
func (v *sourceView) installScanned(req api.GitInstallRequest, via *api.ZIPNote) {
	e, t := v.e, v.e.T
	async(e, func(ctx context.Context) (api.GitInstallResponse, error) {
		return e.API.GitInstall(via.Context(ctx), req)
	}, func(res api.GitInstallResponse, err error) {
		v.installing.Set("")
		e.Queries.EverySkillStale()
		e.Queries.SourcesChanged()
		if err != nil {
			v.fail(reason(err), "")
			return
		}
		e.WordRefusals(res.Results)
		// What was stopped is asked about, not reported as a failure.
		var asked []string
		if !req.AcceptFindings {
			_, asked = logic.StoppedInstalls(res.Results)
			// The server keeps the scan, so a yes installs what was looked at.
			e.AskRows(res.Results, func(labels []string, judged map[string]string) {
				again := req
				again.SkillPaths, again.AcceptFindings, again.Judged = labels, true, judged
				v.installing.Set("all")
				v.installScanned(again, via)
			})
		}
		var failed []logic.BulkFailedItem
		for _, r := range res.Results {
			if r.Success || slices.Contains(asked, r.Name) {
				continue
			}
			message := t.T("sourceInstallFailed")
			if r.Error != nil && strings.TrimSpace(*r.Error) != "" {
				message = said(strings.TrimSpace(*r.Error))
			}
			failed = append(failed, logic.BulkFailedItem{Name: r.Name, Agent: r.Agent, Error: message})
		}
		_, items := logic.BulkFailureItemsLabel(failed)
		count := len(req.SkillPaths) - len(asked)
		switch len(failed) {
		case 0:
			v.picked.Set(nil)
			if count > 0 {
				v.toast(page.ViaZIP(t, t.T("sourceInstalled", "count", count), via))
			}
		case 1:
			v.fail(t.T("sourceInstallSomeFailedOne", "count", 1), items)
		default:
			v.fail(t.T("sourceInstallSomeFailedMany", "count", len(failed)), items)
		}
	})
}

type errMissing string

func (e errMissing) Error() string { return string(e) }
