package settings

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/store"
)

var (
	logLevels     = []string{"ALL", "ERROR", "WARN", "INFO", "DEBUG", "TRACE"}
	logStatsKey   = query.Key{"log-stats"}
	logEntriesKey = query.Key{"log-entries"}
)

// Tailwind's colors of the level badges and of the level menu.
var (
	red500, red600     = s.Oklch(.637, .237, 25.331), s.Oklch(.577, .245, 27.325)
	amber500, amber600 = s.Oklch(.769, .188, 70.08), s.Oklch(.666, .179, 58.318)
	blue500, blue600   = s.Oklch(.623, .214, 259.815), s.Oklch(.546, .245, 262.881)
	zinc400, zinc500   = s.Oklch(.705, .015, 286.067), s.Oklch(.552, .016, 285.938)

	badges = map[string][2]s.Color{
		"ERROR": {red500.Alpha(.15), red600},
		"WARN":  {amber500.Alpha(.15), amber600},
		"INFO":  {blue500.Alpha(.15), blue600},
		"DEBUG": {zinc500.Alpha(.15), zinc500},
		"TRACE": {zinc400.Alpha(.1), zinc400},
	}
	menuColors = map[string]s.Color{"ERROR": red500, "WARN": amber500, "INFO": blue500, "DEBUG": zinc400, "TRACE": zinc500}
)

func formatSize(bytes int64) string {
	switch {
	case bytes < 1024:
		return fmt.Sprintf("%d B", bytes)
	case bytes < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(bytes)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(bytes)/(1024*1024))
}

// grouped is toLocaleString of a whole number in the app's languages.
func grouped(n int) string {
	out := strconv.Itoa(n)
	for i := len(out) - 3; i > 0; i -= 3 {
		out = out[:i] + "," + out[i:]
	}
	return out
}

// Not a generic method, which the system gofmt cannot read.
func logQuery[T any](h Host, key query.Key, read func(dir string) (T, error)) query.Options[T] {
	return query.Options[T]{Key: key, Fetch: func(context.Context) (T, error) {
		dir, err := h.LogDir()
		if err != nil {
			var none T
			return none, err
		}
		return read(dir)
	}}
}

func (v *view) logs() {
	t := v.e.T
	c := ui.Current()
	search, debounced, level := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal("ALL")
	var cancel func()
	ui.Watch(search.Get, func(typed, _ string) {
		if cancel != nil {
			cancel()
		}
		cancel = c.After(300*time.Millisecond, func() { debounced.Set(typed) })
	})
	stats := page.Use(v.e, logQuery(v.h, logStatsKey, readLogStats))
	// The entries of the filter showing, for the refresh button and the footer.
	current := ui.NewSignal[*page.Query[logPage]](nil).OwnedWrite()
	refresh := func() {
		stats.Refetch()
		if q := current.Peek(); q != nil {
			q.Refetch()
		}
	}
	configuring, clearing := ui.NewSignal(false), ui.NewSignal(false)
	exporting := ui.NewSignal(false)

	kit.Card().Style(s.Padding(0), s.Gap(0)).Children(func() {
		ui.Row().Style(s.Padding(kit.Space2_5, kit.Space4), s.Gap(kit.Space3), s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0))).Children(func() {
				kit.Line(t.T("diagnosticLogs"), kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Semibold)).Role(ui.RoleHeading)
				summary := func() string {
					state := stats.State()
					if !state.HasData {
						return ""
					}
					d := state.Data
					return fmt.Sprintf("%s %s · %s · %d %s", grouped(d.Entries), t.T("entries"), formatSize(d.Size), d.Files, t.T("files"))
				}
				ui.Text(summary).Style(s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.TextColor(kit.Muted))
			})
			ui.Row().Style(s.Gap(kit.Space1), s.Align(s.Center)).Children(func() {
				action := func(icon, name string, click func()) ui.Element {
					return kit.IconOnly(kit.Ghost, kit.ButtonSm, icon, name, click).Tooltip(name)
				}
				action("Cog6Tooth", t.T("logRotationSettings"), func() { configuring.Set(true) })
				action("FolderOpen", t.T("openLogFolder"), func() {
					if dir := stats.State().Data.Dir; dir != "" {
						v.h.Reveal(dir)
					}
				})
				action("ArrowDownTray", t.T("exportLogs"), func() { v.export(exporting) }).Disabled(exporting.Get)
				action("Trash", t.T("clearLogs"), func() { clearing.Set(true) })
				kit.IconOnlyBusy(kit.Ghost, kit.ButtonSm, "ArrowPath", t.T("refresh"), func() bool {
					q := current.Get()
					return q != nil && q.State().Fetching
				}, refresh).Tooltip(t.T("refresh"))
			})
		})
		statsError := func() string {
			if err := stats.State().Err; err != nil {
				return t.T("logStatsLoadError") + ": " + err.Error()
			}
			return ""
		}
		kit.DynamicOn(statsError, func(message string) {
			if message == "" {
				return
			}
			ui.Row().Role(ui.RoleAlert).Label(message).Style(
				s.Gap(kit.Space3), s.Align(s.Center), s.Padding(kit.Space2, kit.Space4),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Border),
			).Children(func() {
				kit.Text(message, kit.TextXS, kit.LineXS, kit.Danger).Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
				kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("retry"), stats.Refetch).
					Disabled(func() bool { return stats.State().Fetching })
			})
		})
		kit.CardContent(func() {
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.Padding(kit.Space3), s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Border)).Children(func() {
				kit.SearchFieldSecondary(search, t.T("searchLogs"))
				ui.Box().Style(s.Width(112), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
					draw := func(name string) {
						color, ok := menuColors[name]
						if !ok {
							color = kit.Foreground
						}
						kit.Line(name, kit.TextSm, kit.LineSm, color)
					}
					kit.SelectBox(level, logLevels, kit.SelectOptions{Secondary: true, NoMark: true, Content: draw, Value: draw}).Label(t.T("logLevel"))
				})
			})

			type filter struct{ level, search string }
			kit.DynamicOn(func() filter { return filter{level.Get(), debounced.Get()} }, func(f filter) {
				wanted := f.level
				if wanted == "ALL" {
					wanted = ""
				}
				q := page.Use(v.e, logQuery(v.h, append(logEntriesKey, f.level, f.search), func(dir string) (logPage, error) {
					return readLog(dir, wanted, f.search)
				}))
				current.Set(q)
				v.logList(q)
			})
		})
		footer := func() string {
			q := current.Get()
			if q == nil {
				return ""
			}
			d := q.State().Data
			if d.Total == 0 {
				return ""
			}
			key := "showingEntries"
			if len(d.Entries) < d.Total {
				key = "showingLatestEntries"
			}
			return t.T(key, "shown", len(d.Entries), "total", d.Total) //keys: showingEntries showingLatestEntries
		}
		ui.Show(func() bool { return footer() != "" }, func() {
			ui.Row().Style(s.Padding(kit.Space2, kit.Space4), s.Justify(s.End)).Children(func() {
				ui.Text(footer).Style(s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.TextColor(kit.Muted))
			})
		})
	})

	v.logConfig(configuring)
	v.clearDialog(clearing)
}

func (v *view) logList(q *page.Query[logPage]) {
	t := v.e.T
	c := ui.Current()
	phase := func() int {
		state := q.State()
		switch {
		case !state.HasData && state.Err == nil:
			return 0
		case state.Err != nil:
			return 1
		case len(state.Data.Entries) == 0:
			return 2
		}
		return 3
	}
	kit.DynamicOn(phase, func(phase int) {
		room := ui.Column().Style(s.Align(s.Center), s.Gap(kit.Space3), s.Padding(kit.Space12, kit.Space4))
		switch phase {
		case 0:
			room.Children(func() { kit.Spinner(24) })
		case 1:
			message := t.T("logLoadError") + ": " + q.State().Err.Error()
			room.Role(ui.RoleAlert).Label(message).Children(func() {
				kit.Text(message, kit.TextSm, kit.LineSm, red500).Style(s.TextAlign(s.Center))
				kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("retry"), q.Refetch).
					Disabled(func() bool { return q.State().Fetching })
			})
		case 2:
			room.Children(func() { kit.Text(t.T("noLogEntries"), kit.TextSm, kit.LineSm, kit.Muted) })
		default:
			type numbered struct {
				n int
				logEntry
			}
			room.Style(s.Padding(0), s.Gap(0), s.Align(s.Stretch))
			room.Children(func() {
				items := func() []numbered {
					var out []numbered
					for i, e := range q.State().Data.Entries {
						out = append(out, numbered{i, e})
					}
					return out
				}
				ui.List(items, func(e numbered) int { return e.n }, func(e numbered, _ ui.ListRow) { logRow(e.logEntry) }).
					Label(t.T("diagnosticLogs")).
					Style(s.Height(func() float32 { return c.Size().Get().Height * .6 }))
			})
		}
	})
}

func logRow(e logEntry) {
	ui.Column().Style(
		s.Padding(kit.Space1_5, kit.Space3), s.Gap(kit.Space0_5), s.Align(s.Stretch),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Border), s.Font("monospace"),
	).Children(func() {
		ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			at := strings.Replace(e.Timestamp, "T", " ", 1)
			kit.Line(at[:min(23, len(at))], kit.TextXS, kit.LineXS, kit.Muted).Style(s.NoShrink(true))
			colors, ok := badges[e.Level]
			if !ok {
				colors = [2]s.Color{s.Transparent, kit.Muted}
			}
			// Tailwind's pairs read 2.6:1 on a contrast theme.
			c := ui.Current()
			shown := func(side int, contrast s.Color) func() s.Color {
				return func() s.Color {
					if c.Preferences().HighContrast {
						return contrast
					}
					return colors[side]
				}
			}
			ui.Row().Style(
				s.Width(51), s.NoShrink(true), s.PaddingX(kit.Space1), s.Radius(4), s.Justify(s.Center), s.Background(shown(0, kit.SurfaceTertiary)),
			).Children(func() {
				kit.Line(e.Level, kit.TextXS, kit.LineXS, colors[1]).Style(s.TextColor(shown(1, kit.Foreground)), s.FontWeight(s.Semibold))
			})
			kit.Line(e.Target, kit.TextXS, kit.LineXS, kit.Muted).Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
		})
		kit.Text(e.Message, kit.TextXS, kit.LineXS, kit.Foreground)
	})
}

func (v *view) export(pending *ui.Signal[bool]) {
	t := v.e.T
	pending.Set(true)
	version, now := v.h.Version(), time.Now()
	path := ""
	v.run(func(context.Context) error {
		dir, err := v.h.LogDir()
		if err != nil {
			return err
		}
		if path, err = v.h.SavePath("aghub-logs-" + now.UTC().Format("2006-01-02") + ".zip"); err != nil || path == "" {
			return err
		}
		return exportLogs(dir, path, version, now)
	}, func(err error) {
		pending.Set(false)
		switch {
		case err != nil:
			v.failure(t.T("exportLogsError") + ": " + err.Error())
		case path != "":
			v.h.Reveal(path)
			v.toast(kit.StatusSuccess, t.T("exportLogsSuccess"), path)
		}
	})
}

// logConfig is the dialog of the rotation settings.
func (v *view) logConfig(open *ui.Signal[bool]) {
	t := v.e.T
	size, keep := ui.NewSignal(""), ui.NewSignal("")
	saved := ui.NewSignal(store.LogConfig{})
	problem := ui.NewSignal("")
	load := func() {
		c, err := v.e.Store.LogConfig()
		if err != nil {
			problem.Set(t.T("logConfigLoadError") + ": " + err.Error())
			return
		}
		problem.Set("")
		saved.Set(c)
		size.Set(strconv.Itoa(int(c.MaxFileSizeMB)))
		keep.Set(strconv.Itoa(int(c.MaxArchives)))
	}
	ui.Watch(open.Get, func(shown, _ bool) {
		if shown {
			load()
		}
	})
	// As in React, whose max only bounds the arrows of its input: any positive
	// number the file can hold is taken.
	number := func(text string) (uint32, bool) {
		n, err := strconv.ParseUint(strings.TrimSpace(text), 10, 32)
		return uint32(n), err == nil && n >= 1
	}
	dirty := func() bool {
		c := saved.Get()
		return problem.Get() == "" && (size.Get() != strconv.Itoa(int(c.MaxFileSizeMB)) || keep.Get() != strconv.Itoa(int(c.MaxArchives)))
	}
	valid := func() bool {
		_, a := number(size.Get())
		_, b := number(keep.Get())
		return a && b
	}
	save := func() {
		a, ok1 := number(size.Peek())
		b, ok2 := number(keep.Peek())
		if !ok1 || !ok2 {
			return
		}
		if err := v.e.Store.SetLogConfig(store.LogConfig{MaxFileSizeMB: a, MaxArchives: b}); err != nil {
			v.toast(kit.StatusDanger, t.T("logConfigSaveError"), err.Error())
			return
		}
		open.Set(false)
		v.success(t.T("logConfigSaved"))
	}
	kit.Modal(open, kit.ModalOptions{Title: t.T("logRotationSettings"), Width: 400}, func() {
		// Where a browser puts React's inline labels and inputs, 16 apart.
		ui.Column().Style(s.Gap(kit.Space4), s.Padding(3, 0), s.Align(s.Stretch)).Children(func() {
			kit.DynamicOn(problem.Get, func(message string) {
				if message != "" {
					v.failed(message, load)
					return
				}
				field := func(label string, value *ui.Signal[string]) {
					// React's own input here, a bordered box rather than HeroUI's field.
					invalid := func() bool {
						_, ok := number(value.Get())
						return !ok
					}
					ui.Column().Style(s.Align(s.Stretch)).Children(func() {
						name := kit.Text(label, kit.TextSm, kit.LineSm, kit.Muted).Style(s.FontWeight(s.Medium))
						in := ui.TextInputBase(value).Keyboard(ui.KeyboardNumber)
						in.LabelledBy(name).Invalid(invalid)
						in.FocusRing(false).Style(
							s.Height(34), s.SingleLine(true), s.PaddingX(kit.Space3), s.PaddingY(kit.Space1_5), s.Radius(4),
							s.FontSize(kit.TextSm), s.FixedLineHeight(kit.LineSm), s.TextColor(kit.Foreground),
							s.BorderWidth(1), s.BorderColor(kit.Border), s.Focused(s.BorderColor(kit.Accent)),
							s.When(invalid, s.BorderColor(kit.Danger)),
						)
						ui.Show(invalid, func() {
							in.ErrorMessage(kit.Text(fmt.Sprintf("1 – %d", uint32(math.MaxUint32)), kit.TextXS, kit.LineXS, kit.Danger).Style(s.MarginTop(kit.Space1)))
						})
					})
				}
				field(t.T("maxFileSizeMb"), size)
				field(t.T("maxArchives"), keep)
				ui.Show(dirty, func() {
					kit.Text(t.T("logRotationSettingsDescription"), kit.TextXS, kit.LineXS, amber500)
				})
			})
		})
	}, func() {
		kit.Button(kit.Tertiary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) })
		kit.Button(kit.Primary, kit.ButtonMd, "", t.T("save"), save).Disabled(func() bool { return !dirty() || !valid() })
	})
}

func (v *view) clearDialog(open *ui.Signal[bool]) {
	t := v.e.T
	pending := ui.NewSignal(false)
	kit.BusyAlertDialog(open, func() string { return t.T("clearLogs") }, kit.AlertOptions{
		Title: t.T("clearLogs"), Body: t.T("clearLogsConfirm"), Width: 420, Danger: true,
		Cancel: t.T("cancel"), Close: t.T("menu.close"),
		Pending: pending.Get,
		OnConfirm: func() {
			pending.Set(true)
			count := 0
			v.run(func(context.Context) error {
				dir, err := v.h.LogDir()
				if err != nil {
					return err
				}
				count, err = clearLogs(dir)
				return err
			}, func(err error) {
				pending.Set(false)
				// A failure may have cleared some of them.
				v.e.Queries.Invalidate(logStatsKey, true)
				v.e.Queries.Invalidate(logEntriesKey, true)
				if err != nil {
					v.toast(kit.StatusDanger, t.T("logsClearError"), err.Error())
					return
				}
				open.Set(false)
				v.success(t.T("logsClearedSuccess", "count", count))
			})
		},
	})
}
