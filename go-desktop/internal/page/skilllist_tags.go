package page

// The rows of components/skill-list.tsx with their tag chips, which SkillList
// draws without.

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// TaggedSkillList is a SkillList whose rows show a skill's tags. A row that
// needs a credential also binds one when its badge is pressed.
type TaggedSkillList struct {
	*SkillList
	// Tags are those of a skill, read and followed by its row.
	Tags func(name string) []string
}

// Virtual is SkillList.Virtual with these rows.
func (l *TaggedSkillList) Virtual(label string) ui.Element {
	list := ui.List(l.rows, listRow.key, func(r listRow, row ui.ListRow) {
		inertRule(r, row)
		if r.kind == skillRow {
			l.taggedItem(r)
			return
		}
		l.row(r)
	})
	list.Label(label).Style(s.Grow(1), s.Basis(s.Px(0)))
	// An element of a list shows only while the list has no rows.
	list.Children(func() {
		kit.Text(l.T.T("noSkillsMatch"), kit.TextSm, kit.LineSm, kit.Muted).
			Style(s.Padding(kit.Space6, kit.Space3), s.TextAlign(s.Center), s.Width(s.Fill))
	})
	return list.Element
}

func (l *TaggedSkillList) taggedItem(r listRow) {
	height := float32(40)
	if r.last {
		height = 36
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(height), s.NoShrink(true), s.PaddingLeft(kit.Space6), s.PaddingRight(kit.Space2), s.Align(s.Stretch)).Children(func() {
		click := func() {
			var siblings []string
			for _, x := range l.rows() {
				if x.kind == skillRow && x.group == r.group {
					siblings = append(siblings, x.name)
				}
			}
			l.Click(r.name, siblings)
		}
		ListItem(r.name, func() bool { return l.Selected(r.name) }, click, func() {
			ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true)).Children(func() {
				if r.starred {
					kit.Icon("Star", 14, kit.Warning)
				}
			})
			kit.Line(r.name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)))
			l.chips(r.name)
			if r.update == "uncheckable" && r.reason == "auth" && l.OnResolveAuth != nil {
				ui.ButtonBase().Style(s.NoShrink(true), s.Cursor(s.CursorPointer)).Label(l.T.T("skillNeedsCredential")).
					OnClick(func() { l.OnResolveAuth(r.name) }).Children(func() { StatusBadge(l.T, r.update, r.reason) })
			} else {
				StatusBadge(l.T, r.update, r.reason)
			}
			if r.count > 0 {
				kit.Line(fmt.Sprint(r.count), kit.TextXS, kit.LineXS, kit.Muted).
					Tooltip(l.T.T("skillInstalledAgentCount", "count", r.count))
			}
		})
	})
}

// chips are up to two tags and a count of the rest: a long list must not push
// the badge and the count off the row.
func (l *TaggedSkillList) chips(name string) {
	joined := func() string { return strings.Join(l.Tags(name), "\x00") }
	ui.Show(func() bool { return joined() != "" }, func() {
		kit.DynamicOn(joined, func(all string) {
			tags := strings.Split(all, "\x00")
			ui.Row().Style(s.Gap(kit.Space1), s.NoShrink(true), s.Align(s.Center)).Children(func() {
				for _, tag := range tags[:min(2, len(tags))] {
					kit.TextChip(kit.Default, tag).Style(s.MaxWidth(96))
				}
				if len(tags) > 2 {
					kit.TextChip(kit.Default, fmt.Sprintf("+%d", len(tags)-2))
				}
			})
		})
	})
}
