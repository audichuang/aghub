package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Pair is one row of a KeyValueEditor, as an environment variable.
type Pair struct{ Key, Value string }

// KeyValues is what a KeyValueEditor edits.
type KeyValues struct {
	rows  *ui.Signal[[]*pairRow]
	spare *pairRow // the empty row shown while there are none
	ids   int
}

type pairRow struct {
	id         int
	key, value *ui.Signal[string]
}

// NewKeyValues returns an editor's value holding pairs.
func NewKeyValues(pairs ...Pair) *KeyValues {
	m := &KeyValues{rows: ui.NewSignalFunc[[]*pairRow](nil, nil)}
	m.Set(pairs...)
	return m
}

func (m *KeyValues) row(p Pair) *pairRow {
	m.ids++
	return &pairRow{id: m.ids, key: ui.NewSignal(p.Key), value: ui.NewSignal(p.Value)}
}

// Set replaces the pairs, as pasting a .env file does.
func (m *KeyValues) Set(pairs ...Pair) {
	rows := make([]*pairRow, len(pairs))
	for i, p := range pairs {
		rows[i] = m.row(p)
	}
	m.spare = m.row(Pair{})
	m.rows.Set(rows)
}

// Pairs returns the rows, empty ones included, as the React editor's value
// holds them.
func (m *KeyValues) Pairs() []Pair {
	var out []Pair
	for _, r := range m.rows.Get() {
		out = append(out, Pair{r.key.Get(), r.value.Get()})
	}
	return out
}

func (m *KeyValues) shown() []*pairRow {
	if rows := m.rows.Get(); len(rows) > 0 {
		return rows
	}
	return []*pairRow{m.spare}
}

// keep makes the spare row, once typed in or added after, the first of the
// pairs.
func (m *KeyValues) keep() {
	if len(m.rows.Peek()) == 0 {
		first := m.spare
		m.spare = m.row(Pair{})
		m.rows.Set([]*pairRow{first})
	}
}

// KeyValueOptions are the texts and the variant of a KeyValueEditor.
type KeyValueOptions struct {
	// Key and Value are the placeholders and the names of the inputs.
	Key, Value, Remove, Add string
	// Error shows under the editor while it returns one; may be nil.
	Error     func() string
	Secondary bool
}

// KeyValueEditor is components/key-pair-editor.tsx.
func KeyValueEditor(m *KeyValues, o KeyValueOptions) ui.Element {
	col := ui.Column().Style(s.Gap(Space2), s.Align(s.Stretch))
	col.Children(func() {
		ui.For(m.shown, func(r *pairRow) int { return r.id }, func(r *pairRow) {
			ui.Row().Style(s.Gap(Space2), s.Align(s.Start)).Children(func() {
				for _, cell := range []struct {
					value *ui.Signal[string]
					name  string
				}{{r.key, o.Key}, {r.value, o.Value}} {
					in := Input(cell.value, o.Secondary).Placeholder(cell.name)
					in.Label(cell.name).Style(s.Grow(1), s.Basis(s.Px(0)))
					in.OnChange(m.keep)
				}
				remove := IconOnly(Ghost, ButtonSm, "XMark", o.Remove, func() {
					var rows []*pairRow
					for _, other := range m.rows.Peek() {
						if other != r {
							rows = append(rows, other)
						}
					}
					m.rows.Set(rows)
				})
				remove.Style(s.MarginTop(Space1)).Disabled(func() bool { return len(m.rows.Get()) == 0 })
			})
		})
		Button(Secondary, ButtonSm, "Plus", o.Add, func() {
			// Adding while only the spare shows gives one row, as there.
			if len(m.rows.Peek()) == 0 {
				m.keep()
				return
			}
			m.rows.Set(append(append([]*pairRow{}, m.rows.Peek()...), m.row(Pair{})))
		}).Style(s.AlignSelf(s.Start))
		if o.Error != nil {
			ui.Show(func() bool { return o.Error() != "" }, func() {
				ui.Text(o.Error).Style(s.FontSize(TextXS), s.FixedLineHeight(LineXS), s.TextColor(Danger))
			})
		}
	})
	return col
}

// FloatingBar is the bar of actions on a multiple selection, over the bottom
// of its parent: a count and what body adds.
func FloatingBar(count func() string, body func()) {
	// The row only centers the bar and takes no pointer. It reaches well past
	// its parent on both sides, so that a column too narrow for the bar neither
	// squeezes it nor moves it off center, as React's does.
	const past = 512
	ui.Row().Style(s.Position(s.Absolute), s.Left(-past), s.Right(-past), s.Bottom(Space6), s.Justify(s.Center)).PassThrough(true).Children(func() {
		bar := ui.Row().Style(
			s.Padding(Space3, Space10), s.Gap(Space4), s.Align(s.Center), s.Radius(100), s.Background(Background.Alpha(.95)),
			s.BorderWidth(1), s.BorderColor(Separator), s.Shadow(floatingShadow),
		).Role(ui.RoleToolbar)
		bar.Children(func() {
			ui.Text(count).Style(s.FontSize(TextSm), s.FixedLineHeight(LineSm), s.FontWeight(s.Medium), s.TextColor(Foreground), s.NoWrap(true))
			ui.Row().Style(s.Gap(Space2)).Children(body)
		})
	})
}

// floatingShadow is Tailwind's shadow-lg.
var floatingShadow = []s.BoxShadow{
	{Y: 10, Blur: 15, Spread: -3, Color: shade(.1)},
	{Y: 4, Blur: 6, Spread: -4, Color: shade(.1)},
}
