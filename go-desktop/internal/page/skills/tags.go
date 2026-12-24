package skills

// components/edit-skill-tags-dialog.tsx.

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// Tags edits the tags of one skill, or of all of a selection: typing adds to
// every name, an X removes from every name.
func (d *Dialogs) Tags(names []string) {
	e, t := d.e, d.e.T
	if len(names) == 0 {
		return
	}
	draft := ui.NewSignal("")
	title := t.T("editTagsFor", "name", names[0])
	if len(names) > 1 {
		title = t.T("editTagsForSelection", "count", len(names))
	}
	apply := func(op, tag string) bool {
		if err := e.Queries.ApplyTag(e.Store, names, op, tag); err != nil {
			d.toast(kit.StatusDanger, err.Error())
			return false
		}
		return true
	}
	// The draft stays when saving it fails.
	add := func() {
		if logic.NormalizeTag(draft.Peek()) != "" && apply("add", draft.Peek()) {
			draft.Set("")
		}
	}
	d.show(func(open *ui.Signal[bool]) {
		tags := page.Use(e, query.SkillTags(e.Store))
		kit.Modal(open, kit.ModalOptions{Title: title, Width: 420}, func() {
			ui.Column().Style(bodyInset, s.Gap(kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				ui.Dynamic(func() {
					st := tags.State()
					switch {
					case !st.HasData && st.Err != nil:
						d.loadFailed(st.Err, func() { tags.Refetch() })
					case !st.HasData:
						kit.Spinner(16)
					default:
						d.tagChips(logic.UnionTags(st.Data, names), func(tag string) { apply("remove", tag) })
					}
				})
				in := kit.Input(draft, true)
				in.Label(t.T("addTag")).Placeholder(t.T("addTagPlaceholder"))
				in.OnSubmit(add)
			})
		}, func() {
			// React asks for "close", which no language has.
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("menu.close"), func() { open.Set(false) })
			kit.Button(kit.Primary, kit.ButtonMd, "", t.T("addTag"), add).
				Disabled(func() bool { return logic.NormalizeTag(draft.Get()) == "" })
		})
	})
}

func (d *Dialogs) tagChips(tags []string, remove func(string)) {
	t := d.e.T
	ui.Row().Style(s.Wrap(true), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
		if len(tags) == 0 {
			kit.Text(t.T("noTagsYet"), kit.TextSm, kit.LineSm, kit.Muted)
			return
		}
		for _, tag := range tags {
			ui.Row().Style(
				s.Padding(kit.Space0_5, kit.Space2), s.Gap(kit.Space1), s.Align(s.Center), s.Radius(100), s.Background(kit.SurfaceSecondary),
			).Children(func() {
				kit.Line(tag, kit.TextXS, kit.LineXS, kit.Foreground)
				label := t.T("removeTag", "tag", tag)
				b := ui.ButtonBase().Style(s.Cursor(s.CursorPointer), s.NoShrink(true)).Label(label).OnClick(func() { remove(tag) })
				b.Group()
				b.Children(func() { kit.Icon("XMark", 12, kit.Muted).Style(s.GroupHover(s.TextColor(kit.Danger))) })
			})
		}
	})
}
