package page

// What the server leaves to the user (native app only): an update that would
// replace the user's edits, and content with known warning signs. Both are asked
// here, by one dialog for the window, and only of what the user started: the
// checks that run by themselves write nothing, so they are never refused.

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

type question struct {
	title, keep, danger string
	body                func()
	ready               func() bool // nil: danger can always be pressed
	yes                 func()
}

// ask shows q now, or after the questions already waiting.
func (e *Env) ask(q *question) {
	e.questions = append(e.questions, q)
	e.Changed()
}

// GuardDialog shows the questions one at a time. The window's view mounts it
// once.
func (e *Env) GuardDialog() {
	open := ui.NewSignal(false)
	shown := ui.NewSignal[*question](nil) // kept while the dialog closes
	next := func() {
		var first *question
		if len(e.questions) > 0 {
			first = e.questions[0]
		}
		if first != nil {
			shown.Set(first)
		}
		open.Set(first != nil)
	}
	ui.Watch(func() int { e.Version(); return len(e.questions) }, func(int, int) { next() })
	ui.Watch(open.Get, func(o, _ bool) {
		if q := shown.Peek(); !o && q != nil && len(e.questions) > 0 && e.questions[0] == q {
			e.questions = e.questions[1:]
			// Closed for a frame, so that the next one opens anew.
			e.Post(nil)
		}
	})
	kit.DynamicOn(shown.Get, func(q *question) {
		if q == nil {
			return
		}
		kit.DecisionDialog(open, kit.DecisionOptions{
			Title: q.title, Keep: q.keep, Danger: q.danger, Close: e.T.T("menu.close"), Width: 520,
			OnDanger: q.yes, Disabled: q.ready,
		}, q.body)
	})
}

// AskEdited asks whether the source may replace one skill the user edited.
func (e *Env) AskEdited(name string, overwrite func()) {
	t := e.T
	e.ask(&question{
		title: t.T("guardEditedTitle", "name", plain(name)), keep: t.T("guardKeepMine"), danger: t.T("guardOverwrite"),
		body: func() { ui.Text(t.T("guardEditedBody")) },
		yes:  overwrite,
	})
}

// ChooseEdited lets the user pick which of the edited skills to replace; none is
// to begin with.
func (e *Env) ChooseEdited(names []string, overwrite func([]string)) {
	if len(names) == 1 {
		e.AskEdited(names[0], func() { overwrite(names) })
		return
	}
	t := e.T
	picked := make([]*ui.Signal[bool], len(names))
	for i := range picked {
		picked[i] = ui.NewSignal(false)
	}
	chosen := func() (out []string) {
		for i, p := range picked {
			if p.Get() {
				out = append(out, names[i])
			}
		}
		return out
	}
	e.ask(&question{
		title: t.T("guardChooseTitle"), keep: t.T("guardKeepAll"), danger: t.T("guardOverwriteChosen"),
		body: func() {
			ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				ui.Text(t.T("guardChooseBody"))
				for i, name := range names {
					kit.CheckboxXS(picked[i], plain(name), kit.CheckOptions{})
				}
			})
		},
		ready: func() bool { return len(chosen()) == 0 },
		yes:   func() { overwrite(chosen()) },
	})
}

// AskFindings asks, once for all of them, about the skills the warning-sign check
// kept out. Nothing of them was written.
func (e *Env) AskFindings(stopped []logic.Stopped, install func()) {
	if len(stopped) == 0 {
		return
	}
	t := e.T
	var title string
	switch {
	case len(stopped) > 1:
		title = t.T("guardStoppedMany", "count", len(stopped))
	case stopped[0].Code == logic.CodeAuditFailed:
		title = t.T("guardUncheckedOne", "name", plain(stopped[0].Skill))
	default:
		title = t.T("guardStoppedOne", "name", plain(stopped[0].Skill))
	}
	e.ask(&question{
		title: title, keep: t.T("guardDoNotInstall"), danger: t.T("guardInstallAnyway"),
		body: func() { e.findings(stopped) },
		yes:  install,
	})
}

// findings lists what was found, as plain text only.
func (e *Env) findings(stopped []logic.Stopped) {
	t := e.T
	// Focusable, so that the keys scroll a long list.
	list := ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true), s.Radius(kit.RadiusSm))
	list.Focusable().Role(ui.RoleGroup).Label(t.T("guardFindings")).Children(func() {
		ui.Text(t.T("guardNothingWritten"))
		for _, st := range stopped {
			ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Role(ui.RoleList).Label(plain(st.Skill)).Children(func() {
				if len(stopped) > 1 {
					kit.Text(plain(st.Skill), kit.TextSm, kit.LineSm, kit.Foreground).Role(ui.RoleHeading).Level(3).
						Style(s.FontWeight(s.Semibold))
				}
				if st.Code == logic.CodeAuditFailed {
					kit.Text(t.T("guardUncheckedBody"), kit.TextSm, kit.LineSm, kit.Foreground)
				}
				for _, f := range st.Findings {
					e.finding(f)
				}
			})
		}
		kit.Text(t.T("guardNoProof"), kit.TextXS, kit.LineXS, kit.Muted)
	})
}

func (e *Env) finding(f api.Finding) {
	ui.Column().Style(
		s.Gap(kit.Space0_5), s.Align(s.Stretch), s.Padding(kit.Space2, kit.Space3), s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary),
	).Role(ui.RoleListItem).Children(func() {
		kit.Text(e.T.T(logic.AuditRuleKey(f.Rule), "rule", plain(f.Rule)), kit.TextSm, kit.LineSm, kit.Foreground)
		at := plain(f.File)
		if f.Line > 0 {
			at += ":" + strconv.Itoa(f.Line)
		}
		small := s.Of(s.Font("monospace"), s.BreakAll(true))
		kit.Text(at, kit.TextXS, kit.LineXS, kit.Muted).Style(small).Selectable()
		if f.Excerpt != "" {
			kit.Text(plain(f.Excerpt), 11, kit.LineXS, kit.Muted).Style(small).Selectable()
		}
	})
}

// plain drops what a name from a skill could reorder or hide the text around it
// with.
func plain(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf) {
			return -1
		}
		return r
	}, text)
}

// WordRefusals puts the app's words on the rows of an install that were refused.
func (e *Env) WordRefusals(rows []api.GitInstallResultEntry) {
	for i, r := range rows {
		if logic.RefusalKey(r.Code) != "" {
			why := e.Why(r.Code, "")
			rows[i].Error = &why
		}
	}
}

// AskRows asks once about the skills of an install that were kept out; again
// gets the names its request listed them by, and the content they are about.
func (e *Env) AskRows(rows []api.GitInstallResultEntry, again func(labels []string, judged map[string]string)) {
	stopped, labels := logic.StoppedInstalls(rows)
	e.AskFindings(stopped, func() { again(labels, logic.JudgedInstalls(rows)) })
}

// Resolve asks what a refused write of one skill needs, and calls again with the
// answer. It is false when code is no refusal, or the answer was already given.
func (e *Env) Resolve(name, code string, findings []api.Finding, judged map[string]string, c logic.Consent, again func(logic.Consent)) bool {
	c.Judged = judged
	switch {
	case code == logic.CodeLocallyEdited && !c.Overwrite:
		e.AskEdited(name, func() {
			c.Overwrite = true
			again(c)
		})
	case logic.IsAuditCode(code) && !c.Accept:
		e.AskFindings([]logic.Stopped{{Skill: name, Code: code, Findings: findings}}, func() {
			c.Accept = true
			again(c)
		})
	default:
		return false
	}
	return true
}

// Why is the line of a failed result: the server's words, unless the failure is
// a refusal, whose words name CLI flags.
func (e *Env) Why(code, message string) string {
	if refusal := logic.RefusalKey(code); refusal != "" {
		return e.T.T(refusal) //keys: guardKeptLine guardBlockedLine guardUncheckedLine guardChangedLine
	}
	return message
}

// ResolveError is Resolve for a route that answers a refusal with an error.
func (e *Env) ResolveError(name string, err error, c logic.Consent, again func(logic.Consent)) bool {
	body := api.ErrorBodyOf(err)
	return body != nil && e.Resolve(name, body.Code, body.Findings, body.Judged, c, again)
}

// UpdateRun is one "update all".
type UpdateRun struct {
	Client  *api.Client
	Batches []logic.SourceUpdateBatch
	// Busy follows the run.
	Busy func(bool)
	// Shown words the server's own text; nil shows it as it is.
	Shown func(string) string
	// After follows a first run whose answer arrived.
	After func()
	// judged is the content the refusals of the run before are about, per request:
	// two scopes can hold the same name.
	judged map[string]map[string]string
}

func judgedKey(req api.ApplySkillUpdatesRequest) string {
	root := ""
	if req.ProjectRoot != nil {
		root = *req.ProjectRoot
	}
	return strings.Join([]string{req.Source, req.Scope, root}, "\x00")
}

// ApplyAll updates every batch of run and says what came of it. A skill the user
// edited is kept and offered, one with warning signs is asked about; what is
// said yes to is sent again.
func (e *Env) ApplyAll(run UpdateRun) { e.applyAll(run, logic.Consent{}) }

func (e *Env) applyAll(run UpdateRun, c logic.Consent) {
	run.Busy(true)
	queries := e.Queries
	go func() {
		var via api.ZIPNote
		judged := map[string]map[string]string{}
		out, _ := logic.ApplyAll(via.Context(context.Background()), run.Batches, func(ctx context.Context, req api.ApplySkillUpdatesRequest) (api.ApplySkillUpdatesResponse, error) {
			header, err := logic.ForwardForSource(run.Client, req.Source)
			if err != nil {
				return api.ApplySkillUpdatesResponse{}, err
			}
			key := judgedKey(req)
			req.OverwriteEdits, req.AcceptFindings, req.Judged = c.Overwrite, c.Accept, run.judged[key]
			res, err := run.Client.ApplySkillUpdates(ctx, req, header)
			for _, row := range res.Results {
				judged[key] = logic.MergeJudged(judged[key], row.Judged)
			}
			if err == nil {
				e.Post(queries.SkillBatchApplied)
			}
			return res, err
		})
		run.judged = judged
		e.Post(func() {
			run.Busy(false)
			queries.AllUpdatesApplied(out.Unconfirmed || len(out.Failures)+out.DefiniteFailureCount > 0)
			edited, stopped := logic.SplitRefusals(&out)
			// Nothing to say of a run that only ran into questions.
			if out.Updated > 0 || len(out.Failures)+out.DefiniteFailureCount > 0 || out.Unconfirmed || len(edited)+len(stopped) == 0 {
				e.applied(run, out, &via)
			}
			e.kept(run, c, edited)
			if len(stopped) > 0 {
				names := make([]string, len(stopped))
				for i, st := range stopped {
					names[i] = st.Skill
				}
				again := run
				again.Batches, again.After = logic.OnlyNames(run.Batches, names), nil
				e.AskFindings(stopped, func() { e.applyAll(again, logic.Consent{Overwrite: c.Overwrite, Accept: true}) })
			}
			if run.After != nil && !out.Unconfirmed {
				run.After()
			}
		})
	}()
}

// applied is the toast of a run.
func (e *Env) applied(run UpdateRun, out logic.ApplyAllOutcome, via *api.ZIPNote) {
	t := e.T
	view := logic.ApplyAllToast(out, func(id string, count *int) string {
		if count == nil {
			return t.T(id) //keys: unknownError sourceUpdateUnconfirmed
		}
		return t.T(id, "count", *count) //keys: sourceUpdatePartialUnconfirmed sourceUpdateSomeFailedOne sourceUpdateSomeFailedMany sourceUpdatesApplied
	})
	status := kit.StatusSuccess
	if view.Kind == "danger" {
		status = kit.StatusDanger
	} else {
		view.Title = ViaZIP(t, view.Title, via)
	}
	if run.Shown != nil {
		view.Description = run.Shown(view.Description)
	}
	e.Toast(kit.ToastOptions{Status: status, Title: view.Title, Description: view.Description, Persist: view.Persistent})
}

// kept says which edited skills a run left as they were, and offers to replace
// chosen ones.
func (e *Env) kept(run UpdateRun, c logic.Consent, names []string) {
	if len(names) == 0 {
		return
	}
	names = slices.Clone(names)
	slices.Sort(names)
	shown := make([]string, len(names))
	for i, name := range names {
		shown[i] = plain(name)
	}
	t := e.T
	list := strings.Join(shown, t.T("guardListSeparator"))
	title := t.T("guardKeptMany", "count", len(names), "names", list)
	if len(names) == 1 {
		title = t.T("guardKeptOne", "names", list)
	}
	e.Toast(kit.ToastOptions{
		Status: kit.StatusAccent, Persist: true, Action: t.T("guardChoose"), ActionVariant: kit.Secondary,
		Title: title,
		OnAction: func() {
			e.ChooseEdited(names, func(chosen []string) {
				again := run
				again.Batches, again.After = logic.OnlyNames(run.Batches, chosen), nil
				e.applyAll(again, logic.Consent{Overwrite: true, Accept: c.Accept})
			})
		},
	})
}
