package kit

// Lists that follow the focus, a select with a search field, forms and plain
// accordions, against the same log of cmd/kitgallery/react/behaviour.mjs.

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func follower(t *testing.T, chosen ...string) (*ui.Tester, *ui.Signal[[]string], *int) {
	selected, escaped := ui.NewSignalFunc(chosen, nil), 0
	tt := newTester(t, func() {
		Button(Primary, ButtonMd, "", "Before", nil)
		ui.Column().OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape {
				escaped++
			}
			return false
		}).Children(func() {
			FollowListBox("Agents", []Option{{ID: "a", Label: "Claude Code"}, {ID: "b", Label: "Codex"}, {ID: "c", Label: "Cursor"}}, selected)
		})
		Button(Primary, ButtonMd, "", "After", nil)
	})
	return tt, selected, &escaped
}

func TestFollowListBox(t *testing.T) {
	tt, selected, escaped := follower(t)
	step := func(key ui.Key, name, id string) {
		t.Helper()
		press(tt, key)
		wantFocus(t, tt, name, "a key")
		if got := strings.Join(selected.Peek(), ","); got != id {
			t.Errorf("on %s %q is chosen, want %q", name, got, id)
		}
	}
	focus(t, tt, "Before")
	step(ui.KeyTab, "Claude Code", "a")
	step(ui.KeyDown, "Codex", "b")
	step(ui.KeyDown, "Cursor", "c")
	step(ui.KeyDown, "Cursor", "c")
	step(ui.KeyHome, "Claude Code", "a")
	step(ui.KeyEnd, "Cursor", "c")
	step(ui.KeyUp, "Codex", "b")
	// Neither choosing it again nor Escape empties the choice.
	step(ui.KeySpace, "Codex", "b")
	step(ui.KeyEscape, "Codex", "b")
	if *escaped != 0 {
		t.Error("Escape went past a list with a choice, and would close a dialog")
	}
	step(ui.KeyTab, "After", "b")
	shiftTab(tt)
	wantFocus(t, tt, "Codex", "Shift+Tab")

	// Typing looks for an option without choosing it.
	tt.Key(0, ui.KeyC)
	press(tt, ui.KeyU)
	wantFocus(t, tt, "Cursor", "typing")
	if got := selected.Peek(); !slices.Equal(got, []string{"b"}) {
		t.Errorf("typing chose %v", got)
	}
	press(tt, ui.KeyEnter)
	if got := selected.Peek(); !slices.Equal(got, []string{"c"}) {
		t.Errorf("Enter chose %v", got)
	}
}

func TestFollowListBoxFromTheEnd(t *testing.T) {
	tt, selected, escaped := follower(t)
	focus(t, tt, "Claude Code")
	selected.Set(nil)
	press(tt, ui.KeyEscape)
	if *escaped != 1 {
		t.Error("Escape stayed in a list with no choice")
	}

	tt, selected, _ = follower(t)
	focus(t, tt, "After")
	shiftTab(tt)
	wantFocus(t, tt, "Cursor", "Shift+Tab into a new list")
	if got := selected.Peek(); !slices.Equal(got, []string{"c"}) {
		t.Errorf("Shift+Tab into it chose %v", got)
	}
	shiftTab(tt)
	wantFocus(t, tt, "Before", "Shift+Tab out of it")

	tt, _, _ = follower(t, "b")
	focus(t, tt, "After")
	shiftTab(tt)
	wantFocus(t, tt, "Codex", "Shift+Tab into a list with a choice")
}

func TestSelectSearch(t *testing.T) {
	selected := ui.NewSignal("none")
	names := map[string]string{"none": "No preset", "anthropic": "Anthropic", "cerebras": "Cerebras", "openai": "OpenAI"}
	tt := newTester(t, func() {
		SelectBox(selected, nil, SelectOptions{
			Name:    func(id string) string { return names[id] },
			Content: func(id string) { Text(names[id]+" row", TextSm, LineSm, Foreground) },
			Search: &SelectSearch{
				Label: "Search presets", Placeholder: "Search by name",
				Match: func(query string) []string {
					ids := []string{"none"}
					for _, id := range []string{"anthropic", "cerebras", "openai"} {
						if strings.Contains(id, query) {
							ids = append(ids, id)
						}
					}
					return ids
				},
				Note: func(query string) string {
					if query == "zz" {
						return "No matching preset"
					}
					return ""
				},
			},
		}).Label("Preset")
	})
	focus(t, tt, "Preset")
	press(tt, ui.KeyEnter)
	wantFocus(t, tt, "No preset", "opening")
	if !tt.HasText("Cerebras row") {
		t.Error("an option does not draw its own content")
	}
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "Search presets", "Tab")
	tt.Type("o")
	press(tt, ui.KeyDown, ui.KeyEnter)
	wantFocus(t, tt, "Search presets", "the keys of the options in the field")
	if exists(tt, "Cerebras") || !exists(tt, "OpenAI") {
		t.Error("the options do not follow what is typed")
	}
	// A pointer over the options leaves the field its focus.
	if err := tt.Hover("OpenAI"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	wantFocus(t, tt, "Search presets", "hovering an option")
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "No preset", "Tab")
	press(tt, ui.KeyDown)
	wantFocus(t, tt, "Anthropic", "Down")
	press(tt, ui.KeyO)
	wantFocus(t, tt, "OpenAI", "typing a letter on an option")
	shiftTab(tt)
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "OpenAI", "coming back to the options")
	press(tt, ui.KeyTab, ui.KeyEscape)
	wantFocus(t, tt, "Search presets", "Escape in a field with text")
	if !exists(tt, "Cerebras") {
		t.Error("Escape did not clear the field")
	}
	tt.Type("zz")
	tt.Advance(time.Second)
	if !tt.HasText("No matching preset") {
		t.Error("no note where nothing matches")
	}
	press(tt, ui.KeyEscape, ui.KeyEscape)
	wantFocus(t, tt, "Preset", "Escape in an empty field")
	if exists(tt, "Search presets") {
		t.Fatal("Escape did not close the popup")
	}
	press(tt, ui.KeyDown, ui.KeyDown, ui.KeyEnter)
	wantFocus(t, tt, "Preset", "choosing")
	if got := selected.Peek(); got != "anthropic" {
		t.Errorf("Enter chose %q", got)
	}
}

func TestSelectKeepsTab(t *testing.T) {
	tt := newTester(t, func() {
		SelectBox(ui.NewSignal("a"), []string{"a", "b"}, SelectOptions{}).Label("Agent")
		Button(Primary, ButtonMd, "", "After", nil)
	})
	focus(t, tt, "Agent")
	press(tt, ui.KeyEnter, ui.KeyDown, ui.KeyTab)
	wantFocus(t, tt, "b", "Tab in the popup")
	shiftTab(tt)
	wantFocus(t, tt, "b", "Shift+Tab in the popup")
	press(tt, ui.KeyEscape)
	wantFocus(t, tt, "Agent", "Escape")
}

func TestFormSubmit(t *testing.T) {
	sent, other, sentPort := 0, 0, ""
	port, name, notes := ui.NewSignal("8080"), ui.NewSignal(""), ui.NewSignal("")
	check, shown := ui.NewSignal(false), ui.NewSignal(true)
	tt := newTester(t, func() {
		ui.Show(shown.Get, func() {
			Form(func() {
				Input(name, false).Label("Name")
				TextArea(notes, 3, false).Label("Notes")
				SearchField(ui.NewSignal(""), "Search")
				NumberField(port, 1, 9000, NumberOptions{Name: "Port", Increase: "Up", Decrease: "Down"})
				_, key := InputGroup(ui.NewSignal(""), func() { Button(Ghost, ButtonSm, "", "Show", nil) })
				key.Label("API key")
				Checkbox(check, "Include", CheckOptions{})
				Switch(ui.NewSignal(false), "Autostart")
				SelectBox(ui.NewSignal("a"), []string{"a", "b"}, SelectOptions{}).Label("Agent")
				Button(Primary, ButtonMd, "", "Other", func() { other++ })
			}, func() { sent++; sentPort = port.Peek() })
		})
		Input(ui.NewSignal(""), false).Label("Elsewhere")
	})
	for i, name := range []string{"Name", "Search", "Port", "API key", "Include", "Autostart"} {
		if name == "Port" { // its name is the group's too
			focus(t, tt, "Search")
			press(tt, ui.KeyTab)
		} else {
			focus(t, tt, name)
		}
		press(tt, ui.KeyEnter)
		if sent != i+1 {
			t.Fatalf("Enter in %s: submitted %d times in all, want %d", name, sent, i+1)
		}
	}
	if check.Peek() {
		t.Error("Enter checked the box too")
	}
	sent = 0
	for _, name := range []string{"Notes", "Agent", "Other", "Elsewhere"} {
		focus(t, tt, name)
		press(tt, ui.KeyEnter)
		press(tt, ui.KeyEscape)
	}
	if sent != 0 || other != 1 || notes.Peek() != "\n" {
		t.Errorf("submitted %d times, pressed Other %d times, notes %q", sent, other, notes.Peek())
	}

	// A number typed is taken before it is sent.
	focus(t, tt, "Search")
	press(tt, ui.KeyTab)
	tt.Key(ui.Super, ui.KeyA)
	tt.Type("99")
	press(tt, ui.KeyEnter)
	if sentPort != "99" || sent != 1 {
		t.Errorf("Enter sent %q, %d times", sentPort, sent)
	}

	// Enter that ends a composition is the input method's.
	focus(t, tt, "Name")
	tt.Compose("ㄋㄧˇ", 3)
	press(tt, ui.KeyEnter)
	if sent != 1 {
		t.Error("Enter submitted while an input method composed")
	}
	tt.Type("你")
	press(tt, ui.KeyEnter)
	if sent != 2 || name.Peek() != "你" {
		t.Errorf("after the composition: submitted %d times, name %q", sent, name.Peek())
	}

	shown.Set(false)
	tt.Advance(time.Second)
	if len(forms) != 0 {
		t.Error("a form that is gone is still kept")
	}
}

func TestEscapeInSearchFieldClosesModal(t *testing.T) {
	open, query := ui.NewSignal(true), ui.NewSignal("doc")
	tt := newTester(t, func() {
		Modal(open, ModalOptions{Title: "Browse", Close: "Close"}, func() { SearchField(query, "Search") }, nil)
	})
	focus(t, tt, "Search")
	press(tt, ui.KeyEscape)
	if query.Peek() != "" || !open.Peek() {
		t.Fatalf("the first Escape left %q, dialog open %v", query.Peek(), open.Peek())
	}
	press(tt, ui.KeyEscape)
	if open.Peek() {
		t.Error("Escape in an empty search field did not close the dialog")
	}
}

func TestPlainAccordion(t *testing.T) {
	one, two := ui.NewSignal(false), ui.NewSignal(false)
	tt := newTester(t, func() {
		PlainAccordion([]FoldItem{
			{Title: "anthropics", Open: one, Head: func() { Text("4 plugins", TextXS, LineXS, Muted) }, Body: func() { ui.Text("skills") }},
			{Title: "local", Open: two, Body: func() { ui.Text("tools") }},
		})
	})
	if !tt.HasText("4 plugins") {
		t.Error("the row does not show its own content")
	}
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "anthropics", "Tab")
	press(tt, ui.KeyEnter)
	press(tt, ui.KeyTab, ui.KeySpace)
	wantFocus(t, tt, "local", "Tab")
	if !one.Peek() || !two.Peek() || !tt.HasText("skills") || !tt.HasText("tools") {
		t.Error("the sections do not open on their own")
	}
	press(tt, ui.KeyEnter)
	if two.Peek() {
		t.Error("Enter does not close a section")
	}
}

func TestCheckboxRow(t *testing.T) {
	on := ui.NewSignal(false)
	tt := newTester(t, func() { CheckboxRow(on, "Codex", SurfaceSecondary, func() { ui.Text("Codex") }) })
	if _, ok := tt.AccessByRole(ui.RoleCheckBox, "Codex"); !ok {
		t.Fatal("no check box of that name")
	}
	focus(t, tt, "Codex")
	press(tt, ui.KeyEnter)
	if on.Peek() {
		t.Error("Enter checked it")
	}
	press(tt, ui.KeySpace)
	if !on.Peek() {
		t.Error("Space did not check it")
	}
}

func TestAvatarImage(t *testing.T) {
	src := ui.NewSignalFunc[ui.ImageSource](nil, nil)
	tt := newTester(t, func() { AvatarImage("egoist", AvatarLg, src.Get, func() { ui.Text("EG") }) })
	if _, ok := tt.AccessByRole(ui.RoleImage, "egoist"); !ok {
		t.Error("no image of that name")
	}
	if !tt.HasText("EG") {
		t.Fatal("no fallback before the picture comes")
	}
	src.Set(ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 4, 4))))
	tt.Advance(time.Second)
	if tt.HasText("EG") {
		t.Error("the fallback stays under the picture")
	}
}

func TestAlertDialogDisabled(t *testing.T) {
	confirmed := 0
	off := ui.NewSignal(true)
	tt := newTester(t, func() {
		AlertDialog(ui.NewSignal(true), AlertOptions{
			Title: "Disable?", Cancel: "Cancel", Confirm: "Disable", Circle: StatusWarning,
			Disabled: off.Get, OnConfirm: func() { confirmed++ },
		})
	})
	_ = tt.Click("Disable")
	if confirmed != 0 {
		t.Error("a disabled Confirm confirmed")
	}
	off.Set(false)
	tt.Advance(time.Second)
	if err := tt.Click("Disable"); err != nil || confirmed != 1 {
		t.Errorf("Confirm ran %d times (%v)", confirmed, err)
	}
}
