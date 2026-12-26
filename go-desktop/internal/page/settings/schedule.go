package settings

import (
	"cmp"
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

var scheduleKey = query.Key{"skill-check-schedule"}

// schedule is SkillCheckScheduleRow of application-panel.tsx.
func (v *view) schedule() {
	t := v.e.T
	q := page.Use(v.e, query.Options[Schedule]{
		Key: scheduleKey, Fetch: func(context.Context) (Schedule, error) { return v.h.Schedule() },
		Retry: func(int, error) bool { return false },
	})
	kept, err := v.e.Store.AghubCLIPath()
	if err != nil {
		v.failure(err.Error())
	}
	stored, draft := ui.NewSignal(kept), ui.NewSignal("")
	// The two writes, each disabling what would race it.
	toggling, saving := ui.NewSignal(false), ui.NewSignal(false)

	type row struct {
		status       Schedule
		read         bool
		stored, fail string
	}
	now := func() row {
		state := q.State()
		r := row{status: state.Data, read: state.HasData, stored: stored.Get()}
		if state.Err != nil {
			r.fail = state.Err.Error()
		}
		return r
	}
	kit.DynamicOn(now, func(r row) {
		// The path the user gave goes first: a GUI's PATH may lack the CLI.
		cli := cmp.Or(r.stored, r.status.CLIPath)
		missing := r.read && cli == ""
		gone := r.status.Gone
		// A job that no longer runs shows as off while switching it on can repair
		// it, and as on, to be removed, when there is no aghub-cli to repair it with.
		repairable := gone != "" && (r.status.CLIPath != "" || r.stored != "" && r.stored != gone)
		description := t.T("skillCheckScheduleDescription")
		if missing {
			description = t.T("skillCheckScheduleNeedCli")
		}
		last := r.status.Last
		summary := t.T("skillCheckScheduleNever")
		switch {
		case r.status.Unavailable:
			summary = t.T("notAvailable")
		case last != (logic.LastSkillCheck{}):
			summary = t.T("skillCheckScheduleLast", "available", last.UpdateAvailable, "failed", last.Failed, "when", last.FinishedAt)
		}
		ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
			if r.fail != "" {
				// An unread schedule is not one that is off.
				v.failed(r.fail, q.Refetch)
			}
			ui.Row().Style(s.Gap(kit.Space4), s.Align(s.Start)).Children(func() {
				ui.Column().Style(s.Gap(kit.Space0_5), s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0))).Children(func() {
					kit.Text(t.T("skillCheckScheduleHeading"), kit.TextSm, 24, kit.Foreground).Style(s.FontWeight(s.Medium))
					muted := func(line string) { kit.Text(line, kit.TextXS, kit.LineXS, kit.Muted) }
					warn := func(line string) { kit.Text(line, kit.TextXS, kit.LineXS, kit.Danger).Role(ui.RoleAlert).Label(line) }
					muted(description)
					if missing {
						muted(t.T("skillCheckScheduleGetCli"))
					}
					switch {
					case repairable:
						warn(t.T("skillCheckScheduleRepair", "path", gone))
					case gone != "":
						warn(t.T("skillCheckScheduleGone", "path", gone))
					case r.status.LastExit != 0:
						warn(t.T("skillCheckScheduleRunFailed", "code", r.status.LastExit))
					}
					muted(summary)
					if r.status.Unread != "" {
						warn(t.T("skillCheckScheduleUnread", "error", r.status.Unread))
					}
					if last.NeedsAuth > 0 {
						muted(t.T("skillCheckScheduleNeedsAuth", "count", last.NeedsAuth))
					}
					if missing || r.stored != "" {
						v.cliPath(q, r.stored, r.status, draft, stored, saving)
					}
				})
				on := ui.NewSignal(r.status.Enabled && !repairable)
				toggle := kit.Switch(on, "").Label(t.T("skillCheckScheduleHeading"))
				toggle.Disabled(func() bool {
					// A job without its aghub-cli can still be switched off.
					return !r.read || r.status.Unavailable || missing && !r.status.Enabled || toggling.Get() || saving.Get()
				})
				toggle.OnChange(func() {
					wanted := on.Peek()
					toggling.Set(true)
					var next Schedule
					v.run(func(context.Context) (err error) {
						next, err = v.h.SetSchedule(wanted, cli)
						return err
					}, func(err error) {
						toggling.Set(false)
						if err != nil {
							on.Set(!wanted)
							v.failure(cmp.Or(err.Error(), t.T("skillCheckScheduleError")))
							return
						}
						if gone != "" && r.stored == gone && next.Enabled {
							// Repaired with the one on PATH: the kept path would
							// fail the next time.
							if err := v.e.Store.SetAghubCLIPath(""); err != nil {
								v.failure(err.Error())
							}
							stored.Set("")
						}
						q.Refetch()
						if next.Enabled {
							v.success(t.T("skillCheckScheduleEnabled"))
						} else {
							v.success(t.T("skillCheckScheduleDisabled"))
						}
					})
				})
			})
		})
	})
}

// cliPath is the field for the path of an aghub-cli that PATH does not have.
func (v *view) cliPath(q *page.Query[Schedule], kept string, status Schedule, draft, stored *ui.Signal[string], saving *ui.Signal[bool]) {
	t := v.e.T
	blank := func() bool { return strings.TrimSpace(draft.Get()) == "" }
	save := func() {
		typed := strings.TrimSpace(draft.Peek())
		if typed == "" || saving.Peek() || status.Unavailable {
			return
		}
		saving.Set(true)
		var resolved string
		v.run(func(context.Context) (err error) {
			if resolved, err = v.h.ResolveCLI(typed); err != nil {
				return err
			}
			// Registered anew before the path is kept: the task of the system
			// still runs the old program.
			if status.Enabled {
				_, err = v.h.SetSchedule(true, resolved)
			}
			return err
		}, func(err error) {
			saving.Set(false)
			if err == nil {
				err = v.e.Store.SetAghubCLIPath(resolved)
			}
			if err != nil {
				v.failure(err.Error())
				return
			}
			draft.Set("")
			stored.Set(resolved)
			q.Refetch()
			v.success(t.T("skillCheckScheduleCliPathSaved"))
		})
	}
	ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.PaddingTop(kit.Space1)).Children(func() {
		kit.Form(func() {
			kit.Input(draft, true).
				Placeholder(cmp.Or(kept, t.T("skillCheckScheduleCliPathPlaceholder"))).
				Label(t.T("skillCheckScheduleCliPathLabel")).
				Disabled(status.Unavailable)
		}, save).Style(s.Width(288), s.Align(s.Stretch), s.NoShrink(true))
		kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("skillCheckScheduleCliPathSave"), save).
			Disabled(func() bool { return status.Unavailable || blank() || saving.Get() })
	})
}
