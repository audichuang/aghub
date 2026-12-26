package skills

// components/skill-detail.tsx, shown by the skills page and by a project's.

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// DetailOptions describe the detail of one skill.
type DetailOptions struct {
	Name string
	// ProjectPath is the project shown, "" for the global scope.
	ProjectPath string
	// Skill is the skill of that name as it is now, false once it is gone.
	Skill func(name string) (page.SkillGroup, bool)
	// Dialogs is the page's, which draws the one that is open.
	Dialogs *Dialogs
	// OpenSource shows the source view of a coordinate.
	OpenSource func(coordinate string)
}

type detail struct {
	e     *page.Env
	o     DetailOptions
	scope string // the page's: "global" or "project"

	version *ui.Signal[int] // of what follows
	// gen counts the files shown, so that a late answer of another one is
	// dropped.
	gen                    int
	actionErr              *failure // the last action that did not work
	allLocations           bool
	applying               string // the skill whose update is being applied
	showContent, showFiles *ui.Signal[bool]

	globalLock  *page.Query[api.GlobalSkillLockResponse]
	projectLock *page.Query[api.ProjectSkillLockResponse]
	updates     *page.Query[[]api.SkillUpdateResponse]
	usage       *page.Query[[]api.SkillUsageResponse]
	stars       *page.Query[[]string]
	editors     *page.Query[[]api.ToolInfoDto]
	prefs       *page.Query[logic.IntegrationPreferences]
	content     *page.Query[string]
	tree        *page.Query[api.SkillTreeNodeResponse]
}

// failure is an action that did not work, named by the string of its button.
type failure struct {
	title, reason string
	retry         func()
}

// Detail fills its parent with the skill o names. Make it in a ui.DynamicOn
// that is keyed by the name: it reads what it shows and keeps its own state.
func Detail(e *page.Env, o DetailOptions) {
	d := &detail{
		e: e, o: o, scope: "global",
		version: ui.NewSignal(0),
	}
	if o.ProjectPath == "" {
		d.globalLock = page.Use(e, query.GlobalSkillLock(e.API))
		// Usage is the user's own, so a project's skill would show another's.
		d.usage = page.Use(e, query.SkillUsage(e.API))
	} else {
		d.scope = "project"
		d.projectLock = page.Use(e, query.ProjectSkillLock(e.API, o.ProjectPath))
	}
	// What the last check said; only the button here or the page's own runs one.
	checks := query.UpdateChecks(e.API, d.scope, o.ProjectPath, false)
	checks.Disabled = true
	d.updates = page.Use(e, checks)
	d.stars = page.Use(e, query.StarredSkills(e.Store))
	d.editors = page.Use(e, query.CodeEditors(e.API))
	d.prefs = page.Use(e, query.IntegrationPreferences(e.Store))

	// The files follow the place the skill is read from.
	kit.DynamicOn(d.path, func(at string) {
		d.gen++
		d.content, d.tree, d.actionErr, d.allLocations = nil, nil, nil, false
		d.showContent, d.showFiles = ui.NewSignal(false), ui.NewSignal(false) // closed for another place
		if at != "" {
			d.content = page.Use(e, query.SkillContent(e.API, at, d.scope, o.ProjectPath))
			d.tree = page.Use(e, query.SkillTree(e.API, at, d.scope, o.ProjectPath))
		}
		var shown [2]int
		kit.DynamicOn(func() [2]int {
			// Both are read either way, or their changes are missed.
			now := [2]int{d.version.Get(), e.Version()}
			if !o.Dialogs.Open() {
				shown = now
			}
			return shown
		}, func([2]int) {
			g, ok := o.Skill(o.Name)
			if !ok {
				return
			}
			d.failedAction()
			d.card(g)
		})
	})
}

func (d *detail) path() string {
	g, ok := d.o.Skill(d.o.Name)
	if !ok {
		return ""
	}
	return deref(g.Items[0].SourcePath)
}

func (d *detail) changed() { d.version.Set(d.version.Peek() + 1) }

// update applies a change on the UI thread.
func (d *detail) update(fn func()) {
	d.e.Post(func() {
		fn()
		d.changed()
	})
}

func (d *detail) lock() []LockEntry {
	if d.globalLock != nil {
		return GlobalEntries(d.globalLock.State().Data)
	}
	return ProjectEntries(d.projectLock.State().Data)
}

// editor is the chosen code editor, else the first installed one, "" for none.
func (d *detail) editor() string {
	if chosen := d.prefs.State().Data.CodeEditor; chosen != "" {
		return chosen
	}
	editors := d.editors.State().Data
	if i := slices.IndexFunc(editors, func(t api.ToolInfoDto) bool { return t.Installed }); i >= 0 {
		return editors[i].ID
	}
	return ""
}

// failedAction stays above the scrolled detail, where it is seen whichever row
// the action was on.
func (d *detail) failedAction() {
	f := d.actionErr
	if f == nil {
		return
	}
	t := d.e.T
	ui.Box().Style(s.Padding(kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
		page.ErrorCard(t.T("connStatusError"), f.title, f.reason, func() {
			kit.IconButton("XMark", 16, 36, kit.Muted, t.T("menu.close"), func() {
				d.actionErr = nil
				d.changed()
			})
			kit.Button(kit.Primary, kit.ButtonMd, "", t.T("retry"), f.retry)
		})
	})
}

// readFailed stands where a part of the detail would, had it been read.
func (d *detail) readFailed(title string, err error) {
	page.ErrorCard(d.e.T.T("connStatusError"), title, page.Reason(err), func() {
		kit.Button(kit.Primary, kit.ButtonMd, "", d.e.T.T("retry"), func() {
			d.content.Refetch()
			d.tree.Refetch()
		})
	})
}

func (d *detail) card(g page.SkillGroup) {
	t := d.e.T
	ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Padding(kit.Space6), s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			d.info(g)
			if d.content == nil {
				return
			}
			if content := ui.Untrack(d.content.State); !content.HasData && content.Err != nil {
				d.readFailed(t.T("skillContent"), content.Err)
			} else if content.Data != "" {
				kit.Accordion(t.T("skillContent"), "", d.showContent, func() {
					ui.Box().Style(s.Padding(kit.Space3), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary)).Children(func() {
						ui.Text(content.Data).Style(s.Font("monospace"), s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS)).Selectable()
					})
				})
			}
			tree := ui.Untrack(d.tree.State)
			if !tree.HasData {
				if tree.Err != nil {
					d.readFailed(t.T("skillFiles"), tree.Err)
				}
				return
			}
			if logic.HasSupplementarySkillFiles(tree.Data) {
				kit.Accordion(t.T("skillFiles"), t.T("skillFilesDescription", "count", logic.CountTreeNodes(tree.Data)), d.showFiles, func() {
					if d.editor() != "" {
						root := tree.Data.Path
						kit.Button(kit.Ghost, kit.ButtonSm, "CodeBracket", t.T("editInEditor"), func() { d.openInEditor(root) }).
							Style(s.AlignSelf(s.Start), s.MarginBottom(kit.Space3))
					}
					treeRows(tree.Data, 1)
				})
			}
		})
	})
}

func (d *detail) info(g page.SkillGroup) {
	t := d.e.T
	skill := g.Items[0]
	kit.Card().Style(s.Padding(kit.Space4), s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Align(s.Start)).Children(func() {
			kit.Text(g.Name, kit.TextXl, kit.LineXl, kit.Foreground).Style(s.FontWeight(s.Semibold)).Selectable()
			if text := deref(skill.Description); text != "" {
				kit.Text(text, kit.TextSm, kit.LineSm, kit.Muted).Style(s.MarginTop(kit.Space2)).Selectable()
			}
			d.usageLine(g.Name)
		})
		d.actions(g)
		ui.Column().Style(s.Gap(kit.Space6), s.Align(s.Stretch)).Children(func() {
			if len(skill.Tools) > 0 {
				kit.Section(fmt.Sprintf("%s (%d)", t.T("tools"), len(skill.Tools)), func() {
					ui.Row().Style(s.Wrap(true), s.Gap(kit.Space1_5)).Children(func() {
						for _, tool := range skill.Tools {
							kit.TextChip(kit.Default.Alpha(.5), tool)
						}
					})
				})
			}
			d.locations(g)
			d.source(g)
			ui.Row().Style(
				s.PaddingTop(kit.Space4), s.Gap(kit.Space3), s.Wrap(true),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Separator),
			).Children(func() {
				kit.Button(kit.Secondary, kit.ButtonMd, "Plus", t.T("transfer"), func() { d.o.Dialogs.Transfer(g, d.o.ProjectPath) })
				kit.Button(kit.Primary, kit.ButtonMd, "Cog6Tooth", t.T("manageAgents"), func() {
					d.o.Dialogs.ManageAgents(func() (page.SkillGroup, bool) { return d.o.Skill(g.Name) }, d.o.ProjectPath)
				})
			})
		})
	})
}

func (d *detail) usageLine(name string) {
	if d.usage == nil {
		return
	}
	rows := ui.Untrack(d.usage.State).Data
	i := slices.IndexFunc(rows, func(u api.SkillUsageResponse) bool { return u.Name == name })
	if i < 0 {
		return
	}
	t, u := d.e.T, rows[i]
	ui.Row().Style(s.MarginTop(kit.Space2), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
		if u.UsageCount == 0 {
			kit.TextChip(kit.Warning.Alpha(.15), t.T("skillUsageNever"))
		} else {
			kit.TextChip(kit.Default.Alpha(.5), t.T("skillUsageUsed", "count", u.UsageCount))
		}
		if u.LastUsedAt != nil && *u.LastUsedAt != 0 {
			// As toLocaleDateString: the system's locale, not the app's language.
			day := i18n.FormatDate(ui.Current().Locale(), time.UnixMilli(*u.LastUsedAt), i18n.DateOptions{})
			kit.Line(day, kit.TextXS, kit.LineXS, kit.Muted)
		}
	})
}

func (d *detail) actions(g page.SkillGroup) {
	t, name := d.e.T, g.Name
	ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
		// As React, a name too short to search for leaves the button dead.
		term := strings.TrimSpace(name)
		search := kit.IconButton("MagnifyingGlass", 20, 44, kit.Muted, t.T("searchOnSkillsSh"), func() {
			d.e.Go("/skills-sh/search?" + url.Values{"q": {term}}.Encode())
		})
		if len([]rune(term)) < 2 {
			search.Disabled(true)
		}
		star, color, label := "StarOutline", kit.Muted, t.T("starSkill")
		if slices.Contains(ui.Untrack(d.stars.State).Data, name) {
			star, color, label = "Star", kit.Warning, t.T("unstarSkill")
		}
		kit.IconButton(star, 20, 44, color, label, func() { d.toggleStar(name) })
		kit.IconButton("Tag", 20, 44, kit.Muted, t.T("manageTags"), func() { d.o.Dialogs.Tags([]string{name}) })
		kit.IconButton("Trash", 16, 44, kit.Muted, t.T("deleteSkill"), func() { d.o.Dialogs.Delete(g, d.o.ProjectPath) })
	})
}

func (d *detail) toggleStar(name string) {
	if err := d.e.Queries.ToggleSkillStar(d.e.Store, name); err != nil {
		d.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: d.e.T.T("favoriteSaveError"), Description: err.Error()})
	}
}

func (d *detail) locations(g page.SkillGroup) {
	var agents []string
	for _, a := range ui.Untrack(d.e.Agents).Info {
		agents = append(agents, a.ID)
	}
	all := logic.BuildLocationGroups(g.Items, agents)
	if len(all) == 0 {
		return
	}
	t, shown := d.e.T, all
	if !d.allLocations && len(all) > 3 {
		shown = all[:2]
	}
	kit.Section(fmt.Sprintf("%s (%d)", t.T("locations"), len(all)), func() {
		ui.Column().Style(s.Gap(kit.Space1_5), s.Align(s.Stretch)).Children(func() {
			for _, l := range shown {
				d.location(g.Name, l)
			}
			if len(all) > 3 {
				icon, label := "ChevronDown", t.T("showMore", "count", len(all)-2)
				if d.allLocations {
					icon, label = "ChevronUp", t.T("showLess")
				}
				ui.ButtonBase().Style(s.Gap(kit.Space1), s.Align(s.Center), s.Justify(s.Start), s.MarginTop(kit.Space2)).Label(label).
					OnClick(func() {
						d.allLocations = !d.allLocations
						d.changed()
					}).Children(func() {
					kit.Icon(icon, 14, kit.Muted)
					kit.Line(label, kit.TextXS, kit.LineXS, kit.Muted)
				})
			}
		})
	})
}

func (d *detail) location(skill string, l logic.LocationGroup) {
	t, agents := d.e.T, ui.Untrack(d.e.Agents)
	var names []string
	for _, x := range l.Installations {
		names = append(names, agents.Name(x.Agent))
	}
	names = slices.Compact(names)
	canonical := deref(l.CanonicalPath)
	kit.Well().Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Start)).Children(func() {
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
				kit.Text(logic.Dir(l.SourcePath), kit.TextXS, kit.LineXS, kit.Foreground).
					Style(s.Font("monospace"), s.Shrink(1)).Tooltip(l.SourcePath)
				if canonical != "" {
					// It only holds the tooltip, but like React's it can be pressed: a
					// button assistive technology cannot invoke reads as broken.
					kit.IconButton("Link", 12, 24, kit.Muted, t.T("symlink"), func() {}).Tooltip(t.T("symlink") + "\n" + logic.Dir(canonical))
				}
			})
			kit.Text(strings.Join(names, ", "), 11, 16.5, kit.Muted).Style(s.MarginTop(kit.Space0_5))
		})
		ui.Row().Style(s.Gap(kit.Space1), s.NoShrink(true)).Children(func() {
			kit.IconButton("Trash", 16, 32, kit.Muted, t.T("delete"), func() { d.o.Dialogs.DeleteLocation(skill, l, d.o.ProjectPath) })
			// Without an installed editor React sends a request that can only fail.
			kit.IconButton("CodeBracket", 16, 32, kit.Muted, t.T("editInEditor"), func() { d.openInEditor(l.SourcePath) }).
				Disabled(ui.Untrack(d.editor) == "")
			kit.IconButton("Folder", 16, 32, kit.Muted, t.T("openFolder"), func() { d.openFolder(l.SourcePath) })
		})
	})
}

func (d *detail) source(g page.SkillGroup) {
	lock := ui.Untrack(d.lock)
	i := slices.IndexFunc(lock, func(e LockEntry) bool { return e.Name == g.Name })
	if i < 0 {
		return
	}
	t, entry := d.e.T, lock[i]
	hash, link, binding := entry.Hash, entry.Link(), entry.Binding(d.scope)
	scope := sourceOf(g.Items[0])
	checks := ui.Untrack(d.updates.State)
	var update api.SkillUpdateResponse
	at := slices.IndexFunc(checks.Data, func(u api.SkillUpdateResponse) bool { return u.Name == g.Name && u.Scope == scope })
	if at >= 0 {
		update = checks.Data[at]
	}
	kit.Section(t.T("installedFrom"), func() {
		kit.Well().Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Start), s.Gap(kit.Space1)).Children(func() {
				ui.Row().Style(s.Gap(kit.Space1_5), s.Align(s.Center)).Children(func() {
					icon := "GlobeAlt"
					if strings.EqualFold(entry.SourceType, "github") {
						icon = "GitHub"
					}
					kit.Icon(icon, 14, kit.Muted)
					kit.Line(entry.Source, kit.TextSm, kit.LineSm, kit.Foreground)
				})
				ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
					ui.Row().Style(s.Align(s.Center)).Children(func() {
						kit.Icon("Hashtag", 12, kit.Muted)
						kit.Line(hash[:min(8, len(hash))], kit.TextXS, kit.LineXS, kit.Muted).Style(s.Font("monospace"))
					})
					if link == "" {
						return
					}
					if at < 0 {
						label := t.T("checkForSkillUpdates")
						if checks.Fetching {
							label = t.T("checkingForSkillUpdates")
						}
						kit.Button(kit.Ghost, kit.ButtonXS, "", label, d.checkUpdates).Disabled(checks.Fetching)
						return
					}
					var resolve func()
					if binding != "" {
						resolve = func() { d.o.Dialogs.BindCredential(binding) }
					}
					d.updateBadge(update, resolve)
					if update.Status == "updateAvailable" {
						label := t.T("apply")
						if d.applying == g.Name {
							label = t.T("applying")
						}
						kit.Button(kit.Secondary, kit.ButtonXS, "ArrowPath", label, func() { d.applyUpdate(update, link) }).Disabled(d.applying != "")
					}
				})
			})
			ui.Row().Style(s.Gap(kit.Space1), s.NoShrink(true)).Children(func() {
				if entry.Source != "" && !strings.EqualFold(entry.SourceType, "local") {
					kit.IconButton("GlobeAlt", 16, 32, kit.Muted, t.T("viewSkillSource"), func() {
						d.o.OpenSource(logic.SourceCoordinate(entry.Source, entry.SourceURL))
					})
				}
				if link != "" {
					kit.IconButton("ArrowPath", 16, 32, kit.Muted, t.T("syncFromSource"), func() {
						d.o.Dialogs.Sync(g, link, entry.SkillPath, d.o.ProjectPath)
					})
					c := ui.Current()
					kit.IconButton("Link", 16, 32, kit.Muted, t.T("openInBrowser"), func() { d.openURL(c, link) })
				}
			})
		})
	})
}

func (d *detail) updateBadge(u api.SkillUpdateResponse, resolve func()) {
	t := d.e.T
	hover := ""
	switch u.Status {
	case "updateAvailable":
		current, available := u.Current[:min(8, len(u.Current))], u.Available[:min(8, len(u.Available))]
		hover = t.T("skillUpdateAvailableTooltip", "current", current, "available", available)
		if at, err := time.Parse(time.RFC3339, deref(u.UpstreamCommitTime)); err == nil {
			day := i18n.FormatDate(ui.Current().Locale(), at.Local(), i18n.DateOptions{})
			hover = t.T("skillUpdateAvailableTooltipDated", "current", current, "available", available, "date", day)
		}
	case "renamed":
		hover = t.T("skillRenamedTooltip", "newName", u.NewName)
	case "uncheckable":
		if u.Reason == "auth" && resolve != nil {
			ui.ButtonBase().Style(s.Cursor(s.CursorPointer)).Label(t.T("skillNeedsCredential")).OnClick(resolve).
				Children(func() { page.StatusBadge(t, u.Status, "auth") })
			return
		}
	}
	if u.Edited {
		page.EditedMark(t)
	}
	badge := ui.Row()
	if hover != "" {
		badge.Tooltip(hover)
	}
	badge.Children(func() { page.StatusBadge(t, u.Status, u.Reason) })
}

// applyUpdate installs what the check found at sourceURL.
func (d *detail) applyUpdate(update api.SkillUpdateResponse, sourceURL string) {
	d.apply(update, sourceURL, logic.Consent{})
}

func (d *detail) apply(update api.SkillUpdateResponse, sourceURL string, c logic.Consent) {
	if d.applying != "" {
		return
	}
	d.applying = update.Name
	d.changed()
	yes := true
	// Install the commit the badge was judged against, or refuse.
	req := api.ApplySkillUpdateRequest{Name: update.Name, Scope: update.Scope, Confirm: &yes, JudgedCommit: update.JudgedCommit,
		OverwriteEdits: c.Overwrite, AcceptFindings: c.Accept, Judged: c.Judged}
	if root := d.o.ProjectPath; root != "" {
		req.ProjectRoot = &root
	}
	queries, client, t := d.e.Queries, d.e.API, d.e.T
	go func() {
		var via api.ZIPNote
		var res api.ApplySkillUpdateResponse
		header, err := logic.ForwardForSource(client, sourceURL)
		if err == nil {
			res, err = client.ApplySkillUpdate(via.Context(context.Background()), req, header)
		}
		queries.SkillFilesRewritten()
		d.update(func() {
			d.applying = ""
			toast := kit.ToastOptions{Status: kit.StatusDanger, Title: t.T("skillUpdateApplyError")}
			switch {
			case err != nil:
				toast.Description = page.Reason(err)
			case !res.Success:
				if d.e.Resolve(update.Name, deref(res.Code), res.Findings, res.Judged, c, func(c logic.Consent) { d.apply(update, sourceURL, c) }) {
					return
				}
				if why := d.e.Why(deref(res.Code), deref(res.Error)); why != "" {
					toast.Title = why
				}
			default:
				toast = kit.ToastOptions{Status: kit.StatusSuccess, Title: page.ViaZIP(t, t.T("skillSyncedSuccessfully"), &via)}
			}
			d.e.Toast(toast)
		})
	}()
}

// checkUpdates runs the update check of the page's scope again.
func (d *detail) checkUpdates() {
	scope, root, queries, client, env, t := d.scope, d.o.ProjectPath, d.e.Queries, d.e.API, d.e, d.e.T
	go func() {
		_, err := query.FetchFresh(context.Background(), queries, query.UpdateChecks(client, scope, root, false))
		if err != nil {
			env.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: t.T("skillUpdateCheckError"), Description: page.Reason(err)})
		}
	}()
}

// act runs an action whose failure shows over the detail, under the name of
// its button.
func (d *detail) act(title string, call func() string, retry func()) {
	d.actionErr = nil
	d.changed()
	shown := d.gen
	go func() {
		if why := call(); why != "" {
			d.update(func() {
				if d.gen == shown {
					d.actionErr = &failure{title, why, retry}
				}
			})
		}
	}()
}

// openInEditor opens at with the chosen code editor.
func (d *detail) openInEditor(at string) {
	editor, client := api.CodeEditorType(d.editor()), d.e.API
	d.act(d.e.T.T("editInEditor"), func() string {
		// React says nothing when this fails.
		if err := client.OpenWithEditor(context.Background(), at, editor); err != nil {
			return page.Reason(err)
		}
		return ""
	}, func() { d.openInEditor(at) })
}

// openFolder shows the folder of the skill at skillPath in the file manager.
func (d *detail) openFolder(skillPath string) {
	client := d.e.API
	d.act(d.e.T.T("openFolder"), func() string {
		if err := client.OpenSkillFolder(context.Background(), skillPath); err != nil {
			return page.Reason(err)
		}
		return ""
	}, func() { d.openFolder(skillPath) })
}

func (d *detail) openURL(c *ui.Context, link string) {
	d.actionErr = nil
	d.changed()
	shown := d.gen
	c.OpenURLThen(link, func(err error) {
		if err != nil && d.gen == shown {
			d.actionErr = &failure{d.e.T.T("openInBrowser"), err.Error(), func() { d.openURL(c, link) }}
			d.changed()
		}
	})
}

func treeRows(n api.SkillTreeNodeResponse, depth int) {
	for _, child := range n.Children {
		ui.Row().Style(s.Padding(kit.Space1_5, kit.Space2), s.PaddingLeft(float32(depth)*kit.Space4+kit.Space2), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			if child.Kind == api.SkillTreeNodeKindDirectory {
				kit.Icon("Folder", 16, kit.Accent)
			} else {
				kit.Icon("Document", 16, kit.Muted)
			}
			kit.Line(child.Name, kit.TextSm, kit.LineSm, kit.Foreground)
		}).Tooltip(child.Path)
		treeRows(child, depth+1)
	}
}
