package skillimport

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// GitOptions describe an ImportGitPanel.
type GitOptions struct {
	// ProjectPath is the project the skills go into, "" for the global scope.
	ProjectPath string
	// InitialURL fills the address, as when installing from a known source.
	InitialURL string
	// OnDone leaves the panel.
	OnDone func()
}

// The steps of the panel, in order: a card opens once its step was reached.
const (
	stepScan = iota
	stepSelect
	stepInstalling
	stepDone
)

type gitPanel struct {
	e   *page.Env
	o   GitOptions
	via api.ZIPNote // the web's ZIP stood in for git

	url, credential, probe  *ui.Signal[string]
	private, urlTried       *ui.Signal[bool]
	step                    *ui.Signal[int]
	open                    [3]*ui.Signal[bool]
	scan                    *ui.Signal[*api.GitScanResponse]
	selected, agents        *ui.Signal[[]string]
	agentsTried, seeded     *ui.Signal[bool]
	scanError, installError *ui.Signal[string]
	scanning, switching     *ui.Signal[bool]
	results                 *ui.Signal[[]api.GitInstallResultEntry]
	preview                 *api.GitScanSkillEntry
	previewing              *ui.Signal[bool]
	token                   *credentialDialog
	// generation is bumped by a reset, so that a scan still in flight is
	// dropped instead of reviving what was cleared.
	generation int
	left       func() bool
}

// ImportGitPanel is ImportGithubSkillPanel.
func ImportGitPanel(e *page.Env, o GitOptions) {
	g := &gitPanel{
		e: e, o: o, left: gone(),
		url: ui.NewSignal(o.InitialURL), credential: ui.NewSignal(""), probe: ui.NewSignal(""),
		private: ui.NewSignal(false), urlTried: ui.NewSignal(false), step: ui.NewSignal(stepScan),
		open:        [3]*ui.Signal[bool]{ui.NewSignal(true), ui.NewSignal(false), ui.NewSignal(false)},
		scan:        ui.NewSignal[*api.GitScanResponse](nil),
		selected:    ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
		agents:      ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
		agentsTried: ui.NewSignal(false), seeded: ui.NewSignal(false),
		scanError: ui.NewSignal(""), installError: ui.NewSignal(""),
		scanning: ui.NewSignal(false), switching: ui.NewSignal(false),
		results:    ui.NewSignalFunc([]api.GitInstallResultEntry(nil), func(_, _ []api.GitInstallResultEntry) bool { return false }),
		previewing: ui.NewSignal(false),
	}
	g.token = newCredentialDialog(e, g.credential.Set)
	ui.Watch(g.private.Get, func(private, _ bool) {
		if !private {
			g.credential.Set("")
		}
	})

	scope := scopeOf(o.ProjectPath)
	coverage := page.Use(e, query.SkillCoverage(e.API, scope, o.ProjectPath))
	existing := page.Use(e, query.SkillList(e.API, scope, o.ProjectPath))

	scroller(func() {
		ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
			ui.Text(e.T.T("importFromGitRepository")).Role(ui.RoleHeading).Level(1).Style(
				s.FontSize(kit.TextXl), s.FixedLineHeight(kit.LineXl), s.FontWeight(s.Semibold), s.TextColor(kit.Foreground),
				s.MarginBottom(kit.Space2),
			)
			g.repositoryCard()
			g.selectCard(coverage, existing)
			g.installCard()
		})
	})
	g.token.view()
	g.previewDialog()
}

// reset drops everything a scan led to. The address and the credential stay.
func (g *gitPanel) reset() {
	g.generation++
	g.probe.Set("")
	g.scan.Set(nil)
	g.selected.Set(nil)
	g.results.Set(nil)
	g.scanError.Set("")
	g.installError.Set("")
	g.scanning.Set(false)
	g.switching.Set(false)
	g.open[1].Set(false)
	g.open[2].Set(false)
	g.step.Set(stepScan)
}

// toggleRepository opens or closes the first card; opening it starts over.
func (g *gitPanel) toggleRepository() {
	if !g.open[0].Peek() {
		g.reset()
	}
	g.open[0].Set(!g.open[0].Peek())
}

func (g *gitPanel) importAnother() {
	g.url.Set(g.o.InitialURL)
	g.private.Set(false)
	g.credential.Set("")
	g.urlTried.Set(false)
	g.agentsTried.Set(false)
	g.agents.Set(nil)
	g.seeded.Set(false)
	g.reset()
	g.open[0].Set(true)
}

type step struct {
	title    func() string
	subtitle func() string // under the title of a closed card, "" for none
	open     *ui.Signal[bool]
	// active is the card of the current step; the others are faded.
	active, reached func() bool
	toggle          func()
	actions         func() // beside the chevron; may be nil
}

// card is one of the panel's collapsible cards.
func card(c step, body func()) {
	closed := func() bool { return !c.open.Get() }
	kit.Card().Style(
		s.When(func() bool { return !c.active() }, s.Opacity(.6)),
		s.When(closed, s.PaddingBottom(kit.Space3)),
	).Children(func() {
		ui.Row().Style(s.Gap(kit.Space3), s.Align(s.Center)).Children(func() {
			head := ui.ButtonBase().OnClick(c.toggle).Expanded(c.open.Get).Disabled(func() bool { return !c.reached() })
			// The card already fades; MyGo would fade a disabled header again.
			head.Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Start), s.Cursor(s.CursorPointer), s.Radius(kit.RadiusSm), s.Disabled(s.Opacity(1)))
			head.Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Start), s.Gap(kit.Space0_5)).Children(func() {
					ui.Text(c.title).Style(s.FontSize(kit.TextBase), s.FixedLineHeight(kit.LineBase), s.FontWeight(s.Semibold), s.TextColor(kit.Foreground))
					kit.DynamicOn(func() string {
						if c.open.Get() || !c.reached() {
							return ""
						}
						return c.subtitle()
					}, func(text string) {
						if text != "" {
							kit.Line(text, kit.TextXS, kit.LineXS, kit.Muted)
						}
					})
				})
			})
			head.Label(c.title)
			if c.actions != nil {
				c.actions()
			}
			chevron := ui.Box().OnClick(func() {
				if c.reached() {
					c.toggle()
				}
			}).AccessHidden(true)
			chevron.Children(func() {
				kit.DynamicOn(c.open.Get, func(open bool) {
					name := "ChevronRight"
					if open {
						name = "ChevronDownOutline"
					}
					kit.Icon(name, 16, kit.Muted)
				})
			})
		})
		ui.Show(c.open.Get, func() {
			ui.Column().Style(s.PaddingX(2), s.Gap(kit.Space5), s.Align(s.Stretch)).Children(body)
		})
	})
}

func (g *gitPanel) urlProblem() string {
	address := strings.TrimSpace(g.url.Get())
	if !g.urlTried.Get() {
		return ""
	}
	if address == "" {
		return g.e.T.T("validationUrlRequired")
	}
	if isHTTPS(address) {
		return ""
	}
	invalid := g.e.T.T("validationUrlInvalid")
	// No locale string says "HTTPS only": the https:// example carries it.
	if u, err := url.Parse(address); err == nil && u.Scheme != "" && u.Scheme != "https" {
		return invalid + " " + g.e.T.T("githubRepoUrlPlaceholder")
	}
	return invalid
}

func isHTTPS(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

// scanRequest sends one scan, with the token a remote connection forwards.
func (g *gitPanel) scanRequest(body api.GitScanRequest, done func(api.GitScanResponse, error)) {
	generation, client := g.generation, g.e.API
	async(g.e, func(ctx context.Context) (api.GitScanResponse, error) {
		header, err := logic.ForwardForSource(client, body.URL)
		if err != nil {
			return api.GitScanResponse{}, err
		}
		return client.GitScan(g.via.Context(ctx), body, header)
	}, func(res api.GitScanResponse, err error) {
		if generation == g.generation {
			done(res, err)
		}
	})
}

func (g *gitPanel) show(res api.GitScanResponse) {
	paths := make([]string, len(res.Skills))
	for i, skill := range res.Skills {
		paths[i] = skill.Path
	}
	g.selected.Set(paths)
	g.scan.Set(&res)
}

func (g *gitPanel) submitScan() {
	g.urlTried.Set(true)
	if g.scanning.Peek() || g.urlProblem() != "" {
		return
	}
	body := api.GitScanRequest{URL: strings.TrimSpace(g.url.Peek())}
	if id := g.credential.Peek(); id != "" {
		body.CredentialID = &id
	}
	g.scanning.Set(true)
	g.scanError.Set("")
	g.scanRequest(body, func(res api.GitScanResponse, err error) {
		g.scanning.Set(false)
		if err != nil {
			g.scanError.Set(reason(err))
			// A token to check is only the advice when one was sent.
			hint := g.e.T.T("scanFailedHint")
			var failed *api.HTTPError
			if errors.As(err, &failed) && failed.NoToken {
				hint = g.e.T.T("scanSourceGoneOrPrivate")
			}
			g.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: g.e.T.T("scanFailed"), Description: hint})
			return
		}
		g.show(res)
		g.open[0].Set(false)
		g.open[1].Set(true)
		g.step.Set(stepSelect)
	})
}

func (g *gitPanel) switchBranch(branch string) {
	previous := g.scan.Peek()
	g.switching.Set(true)
	body := api.GitScanRequest{URL: strings.TrimSpace(g.url.Peek()), Branch: &branch, SessionID: &previous.SessionID}
	g.scanRequest(body, func(res api.GitScanResponse, err error) {
		g.switching.Set(false)
		if err != nil {
			g.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: g.e.T.T("scanFailed"), Description: reason(err)})
			// Remakes the card, which puts the select back on the branch shown.
			same := *previous
			g.scan.Set(&same)
			return
		}
		res.Branches = previous.Branches
		g.show(res)
	})
}

func (g *gitPanel) repositoryCard() {
	t := g.e.T
	card(step{
		title:    func() string { return t.T("repositoryAndCredentials") },
		subtitle: func() string { return redact(g.url.Get()) },
		open:     g.open[0],
		active:   func() bool { return g.step.Get() == stepScan },
		reached:  func() bool { return true },
		toggle:   g.toggleRepository,
	}, func() {
		kit.DynamicOn(g.scanError.Get, func(message string) {
			if message != "" {
				kit.Notice(kit.NoticeOptions{Status: kit.StatusDanger, Description: message})
			}
		})
		kit.Form(func() {
			kit.Field(t.T("githubRepoUrl"), kit.FieldOptions{Required: true, Error: g.urlProblem}, func() ui.Element {
				in := kit.Input(g.url, true).Placeholder(t.T("githubRepoUrlPlaceholder"))
				// The probe runs "git credential fill", so only once the address is
				// committed.
				in.OnFocus(func(focused bool) {
					if !focused {
						g.probe.Set(strings.TrimSpace(g.url.Peek()))
					}
				})
				return in.Element
			})
			g.credentialHint()
			kit.Checkbox(g.private, t.T("privateRepo"), kit.CheckOptions{Secondary: true})
			ui.Show(g.private.Get, func() {
				withCredentials(g.e, func(c credentialChoices) {
					kit.Field(t.T("selectCredential"), kit.FieldOptions{}, func() ui.Element {
						return kit.SelectBox(g.credential, c.ids(), kit.SelectOptions{
							Secondary: true, Name: c.name, Placeholder: t.T("selectCredential"),
							Action: t.T("addToken"), OnAction: func() { g.token.show("") },
						})
					})
				})
			})
			ui.Row().Style(s.PaddingTop(kit.Space2), s.Gap(kit.Space2), s.Justify(s.End)).Children(func() {
				kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), g.o.OnDone)
				kit.DynamicOn(g.scanning.Get, func(scanning bool) {
					if !scanning {
						kit.Button(kit.Primary, kit.ButtonMd, "", t.T("scanRepo"), g.submitScan)
						return
					}
					running(t.T("scanningRepo"))
				})
			})
		}, g.submitScan)
	})
}

// credentialHint says whether the machine of aghub-api already has a Git
// credential for the address.
func (g *gitPanel) credentialHint() {
	t := g.e.T
	kit.DynamicOn(func() string {
		if address := g.probe.Get(); !g.private.Get() && isHTTPS(address) {
			return address
		}
		return ""
	}, func(address string) {
		if address == "" {
			return
		}
		q := page.Use(g.e, query.GitCredentialStatus(g.e.API, g.e.Connection, address))
		kit.DynamicOn(func() api.GitCredentialStatusResponse { return q.State().Data }, func(res api.GitCredentialStatusResponse) {
			host := ""
			if res.Host != nil {
				host = *res.Host
			}
			message := ""
			switch res.Status {
			case "available":
				message = t.T("gitCredAvailable", "host", host)
			case "git_unavailable":
				message = t.T("gitCredUnavailable")
			case "missing":
				message = t.T("gitCredMissing", "host", host)
			}
			if message == "" {
				return
			}
			name := map[string]string{"windows": "Windows", "macos": "macOS", "linux": "Linux"}[res.Platform]
			if name != "" {
				name += " · "
			}
			status := kit.StatusWarning
			if res.Status == "available" {
				status = kit.StatusSuccess
			}
			kit.Notice(kit.NoticeOptions{Status: status, Action: func() {
				ui.RichText(func() {
					ui.Text(name).Style(s.FontWeight(s.Bold))
					ui.Text(message)
				}).Style(
					// The notice sets an action 12px off; this is its text.
					s.MarginTop(-kit.Space3), s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)),
					s.FontSize(kit.TextSm), s.FixedLineHeight(kit.LineSm), s.TextColor(kit.Muted),
				)
			}})
		})
	})
}

func (g *gitPanel) selectCard(coverage *page.Query[[]api.AgentSkillCoverageDto], existing *page.Query[[]api.SkillResponse]) {
	t := g.e.T
	busy := g.switching.Get
	card(step{
		title: func() string { return t.T("selectSkillsToInstall") },
		subtitle: func() string {
			return strconv.Itoa(len(g.selected.Get())) + " " + t.T("skillsSelected")
		},
		open:    g.open[1],
		active:  func() bool { return g.step.Get() == stepSelect },
		reached: func() bool { return g.step.Get() >= stepSelect },
		toggle:  func() { g.open[1].Set(!g.open[1].Peek()) },
		actions: func() {
			ui.Show(func() bool { return g.step.Get() == stepSelect }, func() {
				ui.Row().Style(s.Gap(kit.Space1)).Children(func() {
					kit.Button(kit.Ghost, kit.ButtonSm, "", t.T("selectAll"), func() {
						if res := g.scan.Peek(); res != nil {
							g.show(*res)
						}
					}).Disabled(busy)
					kit.Button(kit.Ghost, kit.ButtonSm, "", t.T("deselectAll"), func() { g.selected.Set(nil) }).Disabled(busy)
				})
			})
		},
	}, func() {
		kit.DynamicOn(g.installError.Get, func(message string) {
			if message != "" {
				kit.Notice(kit.NoticeOptions{Status: kit.StatusDanger, Description: message})
			}
		})
		kit.DynamicOn(g.scan.Get, func(res *api.GitScanResponse) {
			if res == nil {
				return
			}
			ui.Column().Style(s.Gap(kit.Space5), s.Align(s.Stretch)).Children(func() {
				g.branchSelect(res)
				if len(res.Skills) == 0 {
					ui.Row().Style(s.Justify(s.Center), s.PaddingY(kit.Space6)).Children(func() {
						kit.Text(t.T("noSkillsFoundInRepo"), kit.TextSm, kit.LineSm, kit.Muted)
					})
					return
				}
				ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
					for i := range res.Skills {
						g.skillRow(res.Skills[i])
					}
				})
			})
		})
		g.collisions(existing)
		g.destinations(coverage)
	})
}

func (g *gitPanel) branchSelect(res *api.GitScanResponse) {
	if len(res.Branches) == 0 {
		return
	}
	t := g.e.T
	branch := ui.NewSignal(res.CurrentBranch)
	ui.Watch(branch.Get, func(chosen, _ string) {
		if chosen != res.CurrentBranch && slices.Contains(res.Branches, chosen) && !g.switching.Peek() {
			g.switchBranch(chosen)
		}
	})
	kit.Field(t.T("branch"), kit.FieldOptions{Disabled: g.switching.Get}, func() ui.Element {
		return kit.SelectBox(branch, res.Branches, kit.SelectOptions{Secondary: true, Value: func(value string) {
			kit.DynamicOn(g.switching.Get, func(switching bool) {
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

func (g *gitPanel) skillRow(skill api.GitScanSkillEntry) {
	t := g.e.T
	on := func() bool { return slices.Contains(g.selected.Get(), skill.Path) }
	locked := func() bool { return g.step.Get() != stepSelect || g.switching.Get() }
	toggle := func() {
		if !locked() {
			g.selected.Set(logic.ToggleSelection(g.selected.Peek(), skill.Path))
		}
	}
	checked := ui.NewSignal(on())
	ui.Watch(on, func(v, _ bool) { checked.Set(v) })
	ui.Watch(checked.Get, func(v, _ bool) {
		if v != on() {
			toggle()
		}
	})
	row := ui.Row().Style(
		s.Gap(kit.Space3), s.Align(s.Start), s.Padding(kit.Space3), s.Radius(kit.Radius), s.BorderWidth(1), s.BorderColor(kit.Border),
		s.Hover(s.Background(kit.SurfaceSecondary)), s.Cursor(s.CursorPointer),
		s.When(on, s.BorderColor(kit.Accent.Alpha(.3)), s.Background(kit.Accent.Alpha(.05))),
		s.When(locked, s.Opacity(.6)),
	).OnClick(toggle).Role(ui.RoleNone) // the box inside is what VoiceOver reads and presses
	row.Children(func() {
		kit.Checkbox(checked, "", kit.CheckOptions{}).Label(skill.Name).Disabled(locked)
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
			ui.Row().Style(s.Wrap(true), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
				kit.Icon("BookOpen", 16, kit.Muted)
				ui.Text(skill.Name).Style(s.FontSize(kit.TextBase), s.FixedLineHeight(kit.LineBase), s.FontWeight(s.Medium), s.TextColor(kit.Foreground), s.Shrink(1))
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
		kit.IconButton("Eye", 16, kit.ButtonSm, kit.DefaultForeground, t.T("description"), func() {
			g.preview = &skill
			g.previewing.Set(true)
		})
	})
}

func (g *gitPanel) previewDialog() {
	kit.DynamicOn(g.previewing.Get, func(open bool) {
		if open && g.preview != nil {
			previewSkill(g.e, g.previewing, *g.preview)
		}
	})
}

// previewSkill is the dialog over one scanned skill.
func previewSkill(e *page.Env, open *ui.Signal[bool], skill api.GitScanSkillEntry) {
	t := e.T
	titled := func(title string, value func()) {
		ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
			kit.Text(strings.ToUpper(title), kit.TextXS, kit.LineXS, kit.Muted).Style(s.FontWeight(s.Medium))
			value()
		})
	}
	section := func(title, text string) {
		if text != "" {
			titled(title, func() { kit.Text(text, kit.TextSm, kit.LineSm, kit.Foreground).Selectable() })
		}
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	kit.Modal(open, kit.ModalOptions{Title: skill.Name, Width: 448, Close: t.T("menu.close")}, func() {
		ui.Column().Style(s.Padding(kit.Space4, bodyInset(kit.Space4)), s.Gap(kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			section(t.T("description"), skill.Description)
			section(t.T("version"), deref(skill.Version))
			section(t.T("author"), deref(skill.Author))
			titled(t.T("source"), func() {
				kit.Text(skill.Path, kit.TextXS, kit.LineXS, kit.Muted).Selectable().Style(s.Font("monospace"))
			})
		})
	}, func() {
		kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) })
	})
}

// collisionPlace marks, in the text collisions builds, a line that is where a
// skill is rather than its name.
const collisionPlace = "\t"

// collisionList is the nested list under the warning's description.
func collisionList(text string) {
	// The notice sets an action 12px off; React's list is 8px.
	ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.MarginTop(-kit.Space1), s.Align(s.Stretch)).Children(func() {
		for i, line := range strings.Split(text, "\n") {
			place, isPlace := strings.CutPrefix(line, collisionPlace)
			if !isPlace {
				name := kit.Text(line, kit.TextXS, kit.LineXS, kit.Foreground).Style(s.FontWeight(s.Bold))
				if i > 0 {
					name.Style(s.MarginTop(kit.Space1))
				}
				continue
			}
			ui.Row().Children(func() {
				ui.Box().Style(
					s.Width(4), s.Height(4), s.Radius(2), s.Margin(6, kit.Space3-1, 0, 1), s.AlignSelf(s.Start), s.NoShrink(true), s.Background(kit.Foreground),
				)
				kit.Text(place, kit.TextXS, kit.LineXS, kit.Foreground).Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
			})
		}
	})
}

// collisions warns of selected skills that are already installed elsewhere.
func (g *gitPanel) collisions(existing *page.Query[[]api.SkillResponse]) {
	t := g.e.T
	kit.DynamicOn(func() string {
		st := existing.State()
		if st.Err != nil {
			return "failed"
		}
		res := g.scan.Get()
		if res == nil || !st.HasData {
			return ""
		}
		var names []string
		for _, skill := range res.Skills {
			if slices.Contains(g.selected.Get(), skill.Path) {
				names = append(names, skill.Name)
			}
		}
		var lines []string
		for _, c := range logic.FindSkillCollisions(names, locations(st.Data)) {
			if !c.RequiresAdvisory {
				continue
			}
			lines = append(lines, c.Name)
			for _, l := range c.Locations {
				agent := t.T("unknownAgent")
				if l.Agent != "" {
					agent = g.e.Agents().Name(l.Agent)
				}
				where := t.T("unknownLocation")
				if l.SourcePath != nil {
					where = *l.SourcePath
				} else if l.CanonicalPath != nil {
					where = *l.CanonicalPath
				}
				lines = append(lines, collisionPlace+agent+" / "+where)
			}
		}
		return strings.Join(lines, "\n")
	}, func(text string) {
		var o kit.NoticeOptions
		switch text {
		case "":
			return
		case "failed":
			o = kit.NoticeOptions{Status: kit.StatusWarning, Description: t.T("existingSkillCollisionCheckFailed")}
		default:
			o = kit.NoticeOptions{
				Status: kit.StatusWarning, Title: t.T("existingSkillCollisionTitle"),
				Description: t.T("existingSkillCollisionDescription"), Action: func() { collisionList(text) },
			}
		}
		kit.Notice(o).Style(s.MarginTop(kit.Space4))
	})
}

func locations(skills []api.SkillResponse) []logic.SkillLocation {
	out := make([]logic.SkillLocation, len(skills))
	for i, skill := range skills {
		out[i] = logic.SkillLocation{Name: skill.Name, SourcePath: skill.SourcePath, CanonicalPath: skill.CanonicalPath}
		if skill.Agent != nil {
			out[i].Agent = *skill.Agent
		}
	}
	return out
}

// destinations is the agent picker of the second card and its buttons.
func (g *gitPanel) destinations(coverage *page.Query[[]api.AgentSkillCoverageDto]) {
	t := g.e.T
	withAgents(g.e, func(all []api.AgentInfo) {
		agents := mutable(all, scopeOf(g.o.ProjectPath))
		withCoverage(g.e, coverage, func(found logic.Coverage) {
			slots := slotsOf(g.e, agents, found)
			if !g.seeded.Peek() {
				g.seeded.Set(true)
				g.agents.Set(slots.ids)
			}
			keepSlotsWhole(g.agents, found, slots.ids)
			slots.picker(g.e, g.agents, func() string {
				if g.agentsTried.Get() && len(slots.ids) > 0 && len(g.agents.Get()) == 0 {
					return t.T("validationAgentsRequired")
				}
				return ""
			})
		})
	})
	ui.Show(func() bool { return g.step.Get() == stepSelect }, func() {
		ui.Row().Style(s.PaddingTop(kit.Space2), s.Gap(kit.Space2), s.Justify(s.End)).Children(func() {
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("back"), g.toggleRepository)
			kit.DynamicOn(func() bool { return coverage.State().Fetching && !coverage.State().HasData }, func(loading bool) {
				if loading {
					running(t.T("loadingDestinations"))
					return
				}
				kit.Button(kit.Primary, kit.ButtonMd, "", t.T("installSelected"), func() { g.install(coverage) }).Disabled(func() bool {
					return len(g.selected.Get()) == 0 || g.switching.Get() || !coverageReady(g.e, coverage)
				})
			})
		})
	})
}

func (g *gitPanel) install(coverage *page.Query[[]api.AgentSkillCoverageDto]) {
	e := g.e
	res := g.scan.Peek()
	if res == nil || g.step.Peek() != stepSelect || !coverageReady(e, coverage) || g.switching.Peek() || len(g.selected.Peek()) == 0 {
		return
	}
	slots := slotsOf(e, mutable(e.Agents().UsableInfo(), scopeOf(g.o.ProjectPath)), coverageByID(coverage.Observer.State().Data))
	// An empty list, not null, when every agent reads the master store itself.
	agents := []string{}
	for _, id := range g.agents.Peek() {
		if slices.Contains(slots.ids, id) {
			agents = append(agents, id)
		}
	}
	g.agentsTried.Set(true)
	if len(slots.ids) > 0 && len(agents) == 0 {
		return
	}
	body := api.GitInstallRequest{
		SessionID: res.SessionID, SkillPaths: slices.Clone(g.selected.Peek()), Agents: agents,
		Scope: scopeOf(g.o.ProjectPath), ProjectRoot: projectRoot(g.o.ProjectPath),
	}
	g.send(body, nil)
}

// send installs body; before is what an earlier send answered for the skills
// that body does not ask for again.
func (g *gitPanel) send(body api.GitInstallRequest, before []api.GitInstallResultEntry) {
	e := g.e
	g.installError.Set("")
	g.open[1].Set(false)
	g.open[2].Set(true)
	g.step.Set(stepInstalling)
	async(e, func(ctx context.Context) (api.GitInstallResponse, error) {
		return e.API.GitInstall(g.via.Context(ctx), body)
	}, func(res api.GitInstallResponse, err error) {
		// A request that failed may still have written something.
		e.Queries.SkillsWritten()
		res.Results = logic.MergeInstall(before, res.Results, body.SkillPaths)
		e.WordRefusals(res.Results)
		if err == nil && !body.AcceptFindings {
			// The server keeps the scan, so a yes installs what was looked at.
			e.AskRows(res.Results, func(labels []string, judged map[string]string) {
				body.SkillPaths, body.AcceptFindings, body.Judged = labels, true, judged
				g.send(body, res.Results)
			})
		}
		if g.left() {
			g.tellUnseen(res, err)
			return
		}
		if err != nil {
			g.installError.Set(reason(err))
			g.open[2].Set(false)
			g.open[1].Set(true)
			g.step.Set(stepSelect)
			return
		}
		g.results.Set(res.Results)
		g.open[1].Set(false)
		g.open[2].Set(true)
		g.step.Set(stepDone)
	})
}

// tellUnseen reports the failures of an install whose panel is gone.
func (g *gitPanel) tellUnseen(res api.GitInstallResponse, err error) {
	if err != nil {
		g.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: g.e.T.T("skillInstallFailed"), Description: reason(err)})
		return
	}
	for _, r := range res.Results {
		if !r.Success {
			g.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: r.Name + " (" + g.e.Agents().Name(r.Agent) + ")", Description: g.entryError(r)})
		}
	}
}

func (g *gitPanel) entryError(r api.GitInstallResultEntry) string {
	if r.Error != nil && strings.TrimSpace(*r.Error) != "" {
		return said(strings.TrimSpace(*r.Error))
	}
	return g.e.T.T("skillInstallFailed")
}

func (g *gitPanel) summary() string {
	t := g.e.T
	installed, failed := 0, 0
	for _, r := range g.results.Get() {
		if r.Success {
			installed++
		} else {
			failed++
		}
	}
	text := strconv.Itoa(installed) + " " + strings.ToLower(t.T("installed"))
	if failed > 0 {
		text += ", " + strconv.Itoa(failed) + " " + t.T("skillsFailed")
	}
	return page.ViaZIP(t, text, &g.via)
}

func (g *gitPanel) installCard() {
	t := g.e.T
	card(step{
		title: func() string {
			if g.step.Get() == stepDone {
				return t.T("installComplete")
			}
			return t.T("installingSkills")
		},
		subtitle: func() string {
			if g.step.Get() == stepDone {
				return g.summary()
			}
			return ""
		},
		open:    g.open[2],
		active:  func() bool { return g.step.Get() >= stepInstalling },
		reached: func() bool { return g.step.Get() >= stepInstalling },
		toggle:  func() { g.open[2].Set(!g.open[2].Peek()) },
	}, func() {
		kit.DynamicOn(g.step.Get, func(current int) {
			if current == stepInstalling {
				ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Center), s.PaddingY(kit.Space6)).Children(func() {
					kit.Spinner(32)
					kit.Text(t.T("installingSkills"), kit.TextSm, kit.LineSm, kit.Muted)
				})
				return
			}
			g.resultList()
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
				ui.Text(g.summary).Style(s.Grow(1), s.Basis(s.Px(0)), s.FontSize(kit.TextSm), s.FixedLineHeight(kit.LineSm), s.TextColor(kit.Muted))
				kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("importAnother"), g.importAnother)
				kit.Button(kit.Primary, kit.ButtonMd, "", t.T("done"), g.o.OnDone)
			})
		})
	})
}

// resultList is one row for each skill, over all its agents.
func (g *gitPanel) resultList() {
	ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Stretch)).Children(func() {
		results := g.results.Peek()
		var names []string
		for _, r := range results {
			if !slices.Contains(names, r.Name) {
				names = append(names, r.Name)
			}
		}
		for _, name := range names {
			var agents []string
			var failed []api.GitInstallResultEntry
			title := name
			for _, r := range results {
				if r.Name != name {
					continue
				}
				// A refused skill goes by the path asked for, and has no agent
				// when none was to be linked.
				title = cmp.Or(r.Skill, title)
				if r.Agent != "" {
					agents = append(agents, r.Agent)
				}
				if !r.Success {
					failed = append(failed, r)
				}
			}
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Start), s.Padding(kit.Space1_5, kit.Space2)).Children(func() {
				if len(failed) == 0 {
					kit.Icon("CheckCircle", 16, kit.Success).Style(s.MarginTop(kit.Space0_5), s.AlignSelf(s.Start)).Label(g.e.T.T("installSuccess"))
				} else {
					kit.Icon("XCircle", 16, kit.Danger).Style(s.MarginTop(kit.Space0_5), s.AlignSelf(s.Start)).Label(g.e.T.T("installFailed"))
				}
				ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
					kit.Text(title, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
					kit.Text(strings.Join(agents, ", "), kit.TextXS, kit.LineXS, kit.Muted)
					for _, r := range failed {
						kit.Text(r.Agent+": "+g.entryError(r), kit.TextXS, kit.LineXS, kit.Danger)
					}
				})
			})
		}
	})
}
