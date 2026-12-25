package project

// components/remote-directory-picker-dialog.tsx.

import (
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// DirectoryEntry is a directory on a remote machine.
type DirectoryEntry struct{ Name, Path string }

// DirectoryListing is what the Tauri command list_remote_directories answers.
type DirectoryListing struct {
	Path    string
	Entries []DirectoryEntry
}

// ListRemoteDirectories stands for that command, which reads over SSH. Nothing
// in this build speaks SSH (connections.Unavailable is the only Backend), so it
// stays nil and the dialog is not offered.
var ListRemoteDirectories func(ctx context.Context, c logic.Connection, path string) (DirectoryListing, error)

func startPath(path string) string {
	if path = strings.TrimSpace(path); path != "" {
		return path
	}
	return "~"
}

// directoryPicker is shown while open is true, starting at what initial says
// then, and gives the chosen directory to selected.
func directoryPicker(e *page.Env, open *ui.Signal[bool], initial func() string, selected func(path string)) {
	input, browse := ui.NewSignal(""), ui.NewSignal("")
	goTo := func(path string) {
		input.Set(startPath(path))
		browse.Set(startPath(path))
	}
	ui.Watch(open.Get, func(on, _ bool) {
		if on {
			goTo(initial())
		}
	})
	var listing *page.Query[DirectoryListing]
	state := func() query.State[DirectoryListing] {
		e.Version()
		if listing == nil {
			return query.State[DirectoryListing]{Fetching: true}
		}
		return listing.State()
	}
	connection := func() logic.Connection {
		for _, c := range e.Connections() {
			if c.ID == e.Connection {
				return c
			}
		}
		return logic.Connection{ID: e.Connection}
	}

	kit.Modal(open, kit.ModalOptions{Title: e.T.T("remoteDirectoryPickerTitle"), Close: e.T.T("menu.close")}, func() {
		ui.Column().Style(s.Padding(kit.Space2, 5), s.Gap(kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			kit.Form(func() {
				ui.Row().Style(s.Gap(kit.Space2), s.Align(s.End)).Children(func() {
					ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
						why := func() string {
							if st := state(); st.Err != nil && !st.Fetching {
								return st.Err.Error()
							}
							return ""
						}
						kit.Field(e.T.T("projectPath"), kit.FieldOptions{Error: why}, func() ui.Element {
							in := kit.Input(input, true)
							in.Placeholder(e.T.T("remoteProjectPathPlaceholder"))
							return in.Element
						})
					})
					kit.Button(kit.Secondary, kit.ButtonMd, "", e.T.T("goToPath"), func() { goTo(input.Peek()) }).
						Disabled(func() bool { return state().Fetching })
				})
			}, func() { goTo(input.Peek()) })
			ui.Column().Style(
				s.Height(288), s.Radius(kit.RadiusSm), s.BorderWidth(1), s.BorderColor(kit.Border), s.Align(s.Stretch),
				s.Overflow(s.Clip),
			).Children(func() {
				kit.DynamicOn(browse.Get, func(path string) {
					listing = nil
					if path == "" {
						return
					}
					c := connection()
					listing = page.Use(e, query.Options[DirectoryListing]{
						Key: query.Key{"remote-directories", c.ID, path},
						Fetch: func(ctx context.Context) (DirectoryListing, error) {
							return ListRemoteDirectories(ctx, c, path)
						},
						Retry: func(int, error) bool { return false },
					})
					directoryRows(e, state, goTo)
				})
			})
		})
	}, func() {
		kit.Button(kit.Secondary, kit.ButtonMd, "", e.T.T("cancel"), func() { open.Set(false) })
		kit.IconOnly(kit.Secondary, kit.ButtonMd, "ArrowPath", e.T.T("refreshRemoteDirectories"), func() {
			if listing != nil {
				listing.Refetch()
			}
		}).Disabled(func() bool { return state().Fetching })
		kit.Button(kit.Primary, kit.ButtonMd, "", e.T.T("selectCurrentDirectory"), func() {
			selected(state().Data.Path)
			open.Set(false)
		}).Disabled(func() bool { return state().Data.Path == "" })
	})
}

func directoryRows(e *page.Env, state func() query.State[DirectoryListing], goTo func(string)) {
	ui.Dynamic(func() {
		st := state()
		centered := func(body func()) {
			ui.Column().Style(s.Grow(1), s.Gap(kit.Space2), s.Align(s.Center), s.Justify(s.Center)).Children(body)
		}
		switch {
		case !st.HasData && st.Err == nil:
			centered(func() { kit.Spinner(24) })
		case len(st.Data.Entries) == 0:
			text := e.T.T("remoteDirectoryEmpty")
			if st.Err != nil {
				text = e.T.T("remoteDirectoryLoadFailed")
			}
			centered(func() {
				kit.Icon("FolderOpenOutline", 32, kit.Muted)
				kit.Text(text, kit.TextSm, kit.LineSm, kit.Muted)
			})
		default:
			ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
				ui.Column().Style(s.Padding(kit.Space2), s.Gap(kit.Space1), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
					for _, entry := range st.Data.Entries {
						name := entry.Name
						if name == ".." {
							name = e.T.T("parentDirectory")
						}
						page.ListItem(name, func() bool { return false }, func() { goTo(entry.Path) }, func() {
							kit.Icon("FolderOutline", 16, kit.Muted)
							kit.Line(name, kit.TextSm, kit.LineSm, kit.Muted).Style(s.Shrink(1))
							kit.Line(entry.Path, kit.TextXS, kit.LineXS, kit.Muted).Style(s.Shrink(1))
						}).Key(entry.Path)
					}
				})
			})
		}
	})
}
