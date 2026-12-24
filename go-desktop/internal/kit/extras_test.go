package kit

// As behaviour_test.go, from cmd/kitgallery/react/behaviour.mjs.

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// keys types letters one after another, within a typeahead's second.
func keys(tt *ui.Tester, ks ...ui.Key) {
	for _, k := range ks {
		tt.Key(0, k)
		tt.Advance(100 * time.Millisecond)
	}
}

func TestListBoxTypeahead(t *testing.T) {
	agents := []Option{{ID: "claude", Label: "Claude Code"}, {ID: "codex", Label: "Codex"}, {ID: "cursor", Label: "Cursor"}}
	listed, tagged := ui.NewSignalFunc[[]string](nil, nil), ui.NewSignalFunc[[]string](nil, nil)
	tt := newTester(t, func() {
		ListBox("Agents", agents, listed, true)
		TagGroup("Tags", []Option{{ID: "d", Label: "Delta"}, {ID: "e", Label: "Echo"}}, tagged, true, false)
	})
	focus(t, tt, "Claude Code")
	keys(tt, ui.KeyC)
	wantFocus(t, tt, "Claude Code", "c, which the focused option starts with")
	tt.Advance(1200 * time.Millisecond)
	keys(tt, ui.KeyC, ui.KeyU)
	wantFocus(t, tt, "Cursor", "cu")
	if len(listed.Peek()) != 0 {
		t.Errorf("typing chose %v", listed.Peek())
	}
	tt.Advance(1200 * time.Millisecond)
	press(tt, ui.KeyHome)
	keys(tt, ui.KeyC, ui.KeyL, ui.KeySpace)
	wantFocus(t, tt, "Claude Code", "cl and a space")
	if len(listed.Peek()) != 0 {
		t.Errorf("a space in what is typed chose %v", listed.Peek())
	}
	tt.Advance(1200 * time.Millisecond)
	press(tt, ui.KeySpace)
	if !slices.Equal(listed.Peek(), []string{"claude"}) {
		t.Errorf("Space after a pause chose %v", listed.Peek())
	}

	focus(t, tt, "Delta")
	keys(tt, ui.KeyE)
	wantFocus(t, tt, "Delta", "a letter in a tag group, which has no typeahead")
}

func TestDropdownSections(t *testing.T) {
	var ran []string
	chosen := "Local"
	tt := newTester(t, func() {
		item := func(name string) MenuItem {
			return MenuItem{
				Label:   name,
				Checked: func() bool { return chosen == name },
				OnClick: func() { ran = append(ran, name) },
			}
		}
		Dropdown(Button(Primary, ButtonMd, "", "More", nil), []MenuItem{
			{Header: "Select connection"}, item("Local"), item("NAS"),
			{Separator: true},
			{Label: "Manage", OnClick: func() { ran = append(ran, "Manage") }},
		})
	})
	focus(t, tt, "More")
	press(tt, ui.KeyEnter)
	wantFocus(t, tt, "Local", "opening, past the header")
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Select connection"); !ok {
		t.Error("the section is not named by its header")
	}
	if info, ok := tt.AccessByRole(ui.RoleMenuItemRadio, "Local"); !ok || !info.Checked {
		t.Errorf("the chosen connection reads %+v", info)
	}
	if info, ok := tt.AccessByRole(ui.RoleMenuItemRadio, "NAS"); !ok || info.Checked {
		t.Errorf("the other connection reads %+v", info)
	}
	press(tt, ui.KeyDown, ui.KeyDown)
	wantFocus(t, tt, "Manage", "Down over the separator")
	press(tt, ui.KeyDown)
	wantFocus(t, tt, "Local", "Down past the last, round to the first")
	press(tt, ui.KeyDown, ui.KeyEnter)
	if !slices.Equal(ran, []string{"NAS"}) {
		t.Errorf("ran %v, want NAS", ran)
	}
}

func TestSelectAction(t *testing.T) {
	value, added := ui.NewSignal("Work"), 0
	tt := newTester(t, func() {
		SelectBox(value, []string{"Work", "Home"}, SelectOptions{Action: "Add token", OnAction: func() { added++ }}).Label("Token")
	})
	focus(t, tt, "Token")
	press(tt, ui.KeyEnter)
	press(tt, ui.KeyDown, ui.KeyDown)
	wantFocus(t, tt, "Add token", "Down to the row under the line")
	press(tt, ui.KeyEnter)
	if added != 1 || value.Peek() != "Work" {
		t.Errorf("added %d times, value %q; want once and Work", added, value.Peek())
	}
	if exists(tt, "Add token") {
		t.Error("the list stayed open")
	}
}

func TestNumberField(t *testing.T) {
	port := ui.NewSignal("")
	tt := newTester(t, func() {
		NumberField(port, 1, 65535, NumberOptions{Name: "Port", Decrease: "Less", Increase: "More"})
		Button(Primary, ButtonMd, "", "After", nil)
	})
	input := func() ui.AccessInfo {
		info, _ := tt.AccessByRole(ui.RoleTextField, "Port")
		return info
	}
	want := func(value, shown, after string) {
		t.Helper()
		if got := input().Value; port.Peek() != value || got != shown {
			t.Errorf("after %s the value is %q shown as %q, want %q as %q", after, port.Peek(), got, value, shown)
		}
	}
	// The group has the input's name too, so it is reached by a press.
	click := func() {
		tt.ClickAt(input().Bounds.Center())
		tt.Advance(time.Second)
	}
	// The buttons are no stops of Tab.
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "Port", "Tab")
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "After", "Tab from the input")
	click()

	press(tt, ui.KeyUp)
	want("1", "1", "Up from empty")
	press(tt, ui.KeyDown)
	want("1", "1", "Down at the least")
	if info, _ := tt.AccessNamed("Less"); !info.Disabled {
		t.Error("the decrease button works at the least")
	}
	press(tt, ui.KeyEnd)
	want("65535", "65,535", "End")
	press(tt, ui.KeyHome)
	want("1", "1", "Home")
	press(tt, ui.KeyPageUp)
	want("2", "2", "Page Up")

	replace := func(text string) {
		click()
		tt.Key(ui.Super, ui.KeyA)
		tt.Key(0, ui.KeyBackspace)
		tt.Type(text)
		tt.Advance(time.Second)
	}
	replace("22ab-")
	want("2", "22", "typing letters, before it is committed")
	press(tt, ui.KeyEnter)
	want("22", "22", "Enter")
	replace("99999")
	press(tt, ui.KeyTab)
	want("65535", "65,535", "leaving with too much")
	replace("0")
	press(tt, ui.KeyEnter)
	want("1", "1", "Enter with too little")
	replace("")
	press(tt, ui.KeyTab)
	want("", "", "leaving it empty")

	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	want("1", "1", "the increase button")
	wantFocus(t, tt, "Port", "the increase button")
	port.Set("8022")
	tt.Advance(time.Second)
	want("8022", "8,022", "the app setting it")
}

func TestLink(t *testing.T) {
	clicks := 0
	tt := newTester(t, func() { Link("Generate token", func() { clicks++ }) })
	focus(t, tt, "Generate token")
	press(tt, ui.KeySpace)
	if clicks != 0 {
		t.Error("Space followed the link")
	}
	press(tt, ui.KeyEnter)
	if clicks != 1 {
		t.Errorf("Enter clicked %d times", clicks)
	}
	if _, ok := tt.AccessByRole(ui.RoleLink, "Generate token"); !ok {
		t.Error("it does not read as a link")
	}
}

func TestInputGroup(t *testing.T) {
	value, shown := ui.NewSignal(""), 0
	tt := newTester(t, func() {
		_, in := InputGroup(value, func() { Button(Ghost, ButtonSm, "", "Show", func() { shown++ }) })
		in.Label("Key")
	})
	focus(t, tt, "Key")
	tt.Type("sk")
	tt.Advance(time.Second)
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "Show", "Tab")
	press(tt, ui.KeyEnter)
	if value.Peek() != "sk" || shown != 1 {
		t.Errorf("value %q, suffix pressed %d times", value.Peek(), shown)
	}
}

func TestScrollShadow(t *testing.T) {
	state := ui.NewScrollState()
	tt := newTester(t, func() {
		ScrollShadow(24, func() {
			for range 20 {
				ui.Box().Style(s.Height(20), s.NoShrink(true), s.Background(s.RGB(0, 0, 0)))
			}
		}).Style(s.Width(40), s.Height(100)).TrackScroll(state)
	})
	// How dark the black rows come out, 0 black and 255 the white window.
	at := func(y int) uint32 {
		img := tt.Image()
		scale := img.Bounds().Dx() / 800
		r, _, _, _ := img.At(10*scale, y*scale).RGBA()
		return r >> 8
	}
	if at(1) > 20 || at(98) < 150 {
		t.Errorf("at the top the edges are %d and %d, want the bottom alone faded", at(1), at(98))
	}
	state.ScrollTo(0, 100)
	tt.Advance(time.Second)
	if at(1) < 150 || at(98) < 150 {
		t.Errorf("in the middle the edges are %d and %d, want both faded", at(1), at(98))
	}
	state.ScrollTo(0, 1000)
	tt.Advance(time.Second)
	if at(1) < 150 || at(98) > 20 {
		t.Errorf("at the end the edges are %d and %d, want the top alone faded", at(1), at(98))
	}
}
