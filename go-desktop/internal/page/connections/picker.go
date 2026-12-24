package connections

// components/remote-directory-picker-dialog.tsx.

import (
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

type picker struct {
	m        *Manager
	open     *ui.Signal[bool]
	input    *ui.Signal[string]
	browsing string
	listing  *DirectoryListing // of browsing, nil before it answers or when it cannot
	err      error
	fetching bool
	seq      int
}

// DirectoryPicker is the dialog choosing a directory of the active remote,
// shown while open is true: it starts at initial() ("~" when empty) and gives
// select the directory the listing names. Call it in a view, once Mount has run.
func DirectoryPicker(e *page.Env, open *ui.Signal[bool], initial func() string, choose func(path string)) {
	m := For(e)
	if m == nil {
		return
	}
	t := e.T
	p := &picker{m: m, open: open, input: ui.NewSignal("")}
	ui.Watch(open.Get, func(shown, was bool) {
		switch {
		case shown && !was:
			p.listing, p.browsing = nil, ""
			p.browse(initial())
		case !shown && was:
			p.seq++
		}
	})
	submit := func() {
		if !p.fetching {
			p.browse(p.input.Peek())
		}
	}
	kit.Modal(open, kit.ModalOptions{Title: t.T("remoteDirectoryPickerTitle"), Close: t.T("menu.close")}, func() {
		// The body's p-2, less the 3px HeroUI gives back at the sides.
		ui.Column().Style(s.Padding(kit.Space2, 5, kit.Space2, 5), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			kit.Form(func() {
				failed := func() string {
					e.Version()
					if p.err == nil {
						return ""
					}
					return m.message(p.err)
				}
				ui.Row().Style(s.Gap(kit.Space2), s.Align(s.End)).Children(func() {
					kit.Field(t.T("projectPath"), kit.FieldOptions{Error: failed}, func() ui.Element {
						return kit.Input(p.input, true).Placeholder(t.T("remoteProjectPathPlaceholder")).Element
					}).Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
					busy := func() bool { e.Version(); return p.fetching }
					kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("goToPath"), submit).Disabled(busy)
				})
			}, submit)
			ui.Column().Style(
				s.MarginTop(kit.Space3), s.Height(listHeight), s.Radius(kit.RadiusSm), s.BorderWidth(1), s.BorderColor(kit.Border),
				s.Overflow(s.Scroll), s.Align(s.Stretch),
			).Children(func() {
				ui.Dynamic(func() {
					e.Version()
					ui.Untrack(func() bool { p.entries(); return true })
				})
			})
		})
	}, func() {
		kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) })
		refresh := kit.IconOnly(kit.Secondary, kit.ButtonMd, "ArrowPathOutline", t.T("refreshRemoteDirectories"), func() {
			p.read(p.browsing)
		})
		refresh.Disabled(func() bool { e.Version(); return p.fetching })
		kit.Button(kit.Primary, kit.ButtonMd, "", t.T("selectCurrentDirectory"), func() {
			if p.listing != nil && p.listing.Path != "" {
				choose(p.listing.Path)
				open.Set(false)
			}
		}).Disabled(func() bool { e.Version(); return p.listing == nil || p.listing.Path == "" })
	})
}

// listHeight is h-72; what fills it takes the height less its border.
const listHeight = 288

// browse puts path in the field and lists it.
func (p *picker) browse(path string) {
	if path = strings.TrimSpace(path); path == "" {
		path = "~"
	}
	p.input.Set(path)
	p.read(path)
}

// read lists path, keeping what shows while the same one is read again. What is
// typed in the field and not sent yet stays.
func (p *picker) read(path string) {
	if path != p.browsing {
		p.listing = nil
	}
	p.browsing, p.err, p.fetching = path, nil, true
	p.seq++
	m, seq, c := p.m, p.seq, p.m.Active()
	m.e.Changed()
	go func() {
		listing, err := m.backend.ListDirectories(context.Background(), c, path)
		m.e.Post(func() {
			if seq != p.seq {
				return
			}
			p.fetching, p.err = false, err
			if err == nil {
				p.listing = &listing
			}
		})
	}()
}

func (p *picker) entries() {
	t := p.m.e.T
	switch {
	case p.listing == nil && p.fetching:
		kit.Centered().Style(s.Height(listHeight - 2)).Children(func() { kit.Spinner(32) })
	case p.listing == nil || len(p.listing.Entries) == 0:
		text := t.T("remoteDirectoryEmpty")
		if p.err != nil {
			text = t.T("remoteDirectoryLoadFailed")
		}
		kit.Centered().Style(s.Height(listHeight-2), s.Gap(kit.Space2)).Children(func() {
			kit.Icon("FolderOpenOutline", 32, kit.Muted)
			kit.Text(text, kit.TextSm, kit.LineSm, kit.Muted)
		})
	default:
		ui.Column().Role(ui.RoleList).Label(t.T("remoteDirectoryPickerTitle")).Style(s.Gap(kit.Space1), s.Padding(kit.Space2), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			for _, entry := range p.listing.Entries {
				name := entry.Name
				if name == ".." {
					name = t.T("parentDirectory")
				}
				row := ui.ButtonBase().Label(name).Key(entry.Path).Style(
					s.MinHeight(36), s.PaddingX(kit.Space2), s.Gap(kit.Space2), s.Radius(kit.RadiusItem), s.NoShrink(true),
					s.Align(s.Center), s.Justify(s.Start), s.Hover(s.Background(kit.SurfaceSecondary)), s.Cursor(s.CursorPointer),
				)
				row.OnClick(func() { p.browse(entry.Path) })
				row.Children(func() {
					kit.Icon("FolderOutline", 16, kit.Muted)
					kit.Line(name, kit.TextSm, kit.LineSm, kit.Muted)
					kit.Line(entry.Path, kit.TextXS, kit.LineXS, kit.Muted)
				})
			}
		})
	}
}
