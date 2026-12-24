package kit

// The keys and the focus of every composite component, as the same HeroUI
// components behaved in a browser (cmd/kitgallery/react/behaviour.mjs).

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func newTester(t *testing.T, view func()) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(view, 800, 600)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	return tt
}

// focused is the accessible name of the element with the keyboard focus.
func focused(tt *ui.Tester) string {
	name := ""
	for _, info := range tt.AccessAll() {
		if info.Focused {
			name = info.Name
		}
	}
	return name
}

// press sends each key and lets what it starts finish.
func press(tt *ui.Tester, keys ...ui.Key) {
	for _, k := range keys {
		tt.Key(0, k)
		tt.Advance(time.Second)
	}
}

func shiftTab(tt *ui.Tester) {
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Advance(time.Second)
}

func wantFocus(t *testing.T, tt *ui.Tester, name, after string) {
	t.Helper()
	if got := focused(tt); got != name {
		t.Errorf("after %s the focus is on %q, want %q", after, got, name)
	}
}

func focus(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if err := tt.Focus(name); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
}

func exists(tt *ui.Tester, name string) bool {
	_, ok := tt.AccessNamed(name)
	return ok
}

func TestModal(t *testing.T) {
	open, tag := ui.NewSignal(false), ui.NewSignal("")
	tt := newTester(t, func() {
		Button(Primary, ButtonMd, "", "Open", func() { open.Set(true) })
		Modal(open, ModalOptions{Title: "Edit tags", Close: "Close"}, func() {
			Input(tag, true).Label("Tag")
		}, func() {
			Button(Primary, ButtonMd, "", "Add tag", nil)
		})
	})
	focus(t, tt, "Open")
	press(tt, ui.KeyEnter)
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Edit tags"); !ok {
		t.Fatal("Enter on the trigger did not open a dialog of that name")
	}
	wantFocus(t, tt, "Edit tags", "opening")
	for _, name := range []string{"Close", "Tag", "Add tag", "Close"} {
		press(tt, ui.KeyTab)
		wantFocus(t, tt, name, "Tab")
	}
	press(tt, ui.KeyTab)
	shiftTab(tt)
	wantFocus(t, tt, "Close", "Shift+Tab from the input")

	press(tt, ui.KeyEscape)
	if open.Peek() || exists(tt, "Add tag") {
		t.Fatal("Escape did not close the dialog")
	}
	wantFocus(t, tt, "Open", "Escape")

	press(tt, ui.KeyEnter)
	tt.ClickAt(ui.Point{X: 5, Y: 590})
	tt.Advance(time.Second)
	if open.Peek() {
		t.Error("a press outside did not close the dialog")
	}
}

func TestAlertDialog(t *testing.T) {
	open, pending := ui.NewSignal(false), ui.NewSignal(false)
	confirmed := 0
	tt := newTester(t, func() {
		Button(Primary, ButtonMd, "", "Open", func() { open.Set(true) })
		AlertDialog(open, AlertOptions{
			Title: "Delete provider?", Body: "Gone for good.", Danger: true,
			Cancel: "Cancel", Confirm: "Delete", Close: "Close",
			Pending: pending.Get, OnConfirm: func() { confirmed++; pending.Set(true) },
		})
	})
	focus(t, tt, "Open")
	press(tt, ui.KeyEnter)
	if _, ok := tt.AccessByRole(ui.RoleAlertDialog, "Delete provider?"); !ok {
		t.Fatal("no alert dialog of that name")
	}
	wantFocus(t, tt, "Delete provider?", "opening")
	press(tt, ui.KeyEscape)
	tt.ClickAt(ui.Point{X: 5, Y: 590})
	tt.Advance(time.Second)
	if !open.Peek() {
		t.Fatal("Escape or a press outside closed the alert dialog")
	}
	for _, name := range []string{"Close", "Cancel", "Delete", "Close"} {
		press(tt, ui.KeyTab)
		wantFocus(t, tt, name, "Tab")
	}

	focus(t, tt, "Delete")
	press(tt, ui.KeyEnter)
	if confirmed != 1 || !open.Peek() {
		t.Fatalf("confirmed %d times and open %v, want once and open", confirmed, open.Peek())
	}
	wantFocus(t, tt, "Delete", "confirming, while it pends")
	press(tt, ui.KeyEnter)
	if confirmed != 1 {
		t.Error("a pending confirm ran again")
	}
	focus(t, tt, "Close")
	press(tt, ui.KeyEnter)
	if !open.Peek() {
		t.Fatal("the X closed a pending dialog")
	}

	pending.Set(false)
	tt.Advance(time.Second)
	focus(t, tt, "Cancel")
	press(tt, ui.KeyEnter)
	if open.Peek() {
		t.Fatal("Cancel did not close")
	}
	wantFocus(t, tt, "Open", "closing")
}

func TestSelect(t *testing.T) {
	value := ui.NewSignal("Codex")
	tt := newTester(t, func() {
		SelectBox(value, []string{"Claude Code", "Codex", "Cursor"}, SelectOptions{}).Label("Agent")
	})
	for _, k := range []ui.Key{ui.KeyEnter, ui.KeySpace, ui.KeyDown, ui.KeyUp} {
		focus(t, tt, "Agent")
		press(tt, k)
		wantFocus(t, tt, "Codex", fmt.Sprintf("opening with key %v", k))
		press(tt, ui.KeyEscape)
		wantFocus(t, tt, "Agent", "Escape")
	}

	press(tt, ui.KeyEnter)
	press(tt, ui.KeyDown, ui.KeyDown)
	wantFocus(t, tt, "Cursor", "Down past the last")
	press(tt, ui.KeyHome, ui.KeyUp)
	wantFocus(t, tt, "Claude Code", "Up before the first")
	press(tt, ui.KeyEnd)
	wantFocus(t, tt, "Cursor", "End")
	press(tt, ui.KeyEscape)
	if value.Peek() != "Codex" {
		t.Errorf("Escape chose %q", value.Peek())
	}

	press(tt, ui.KeyEnter, ui.KeyDown, ui.KeyEnter)
	if value.Peek() != "Cursor" {
		t.Errorf("Enter chose %q, want Cursor", value.Peek())
	}
	wantFocus(t, tt, "Agent", "choosing")
}

func TestDropdown(t *testing.T) {
	var ran []string
	tt := newTester(t, func() {
		item := func(name string) MenuItem { return MenuItem{Label: name, OnClick: func() { ran = append(ran, name) }} }
		Dropdown(Button(Primary, ButtonMd, "", "More", nil), []MenuItem{item("Edit"), item("Share"), item("Delete")})
	})
	focus(t, tt, "More")
	press(tt, ui.KeyEnter)
	wantFocus(t, tt, "Edit", "opening")
	press(tt, ui.KeyDown, ui.KeyDown, ui.KeyDown)
	wantFocus(t, tt, "Edit", "Down past the last")
	press(tt, ui.KeyEnd)
	wantFocus(t, tt, "Delete", "End")
	press(tt, ui.KeyHome, ui.KeyTab)
	wantFocus(t, tt, "Edit", "Tab")
	press(tt, ui.KeyEscape)
	wantFocus(t, tt, "More", "Escape")
	if exists(tt, "Share") {
		t.Fatal("Escape left the menu open")
	}
	press(tt, ui.KeyDown)
	wantFocus(t, tt, "Edit", "Down on the trigger")
	press(tt, ui.KeyDown, ui.KeyEnter)
	if !slices.Equal(ran, []string{"Share"}) {
		t.Errorf("ran %v, want Share", ran)
	}
}

func TestTabs(t *testing.T) {
	chosen := ui.NewSignal(0)
	tt := newTester(t, func() {
		Tabs(chosen, "Sections", "Appearance", "Agents", "Logs")
		Button(Primary, ButtonMd, "", "After", nil)
	})
	focus(t, tt, "Appearance")
	for _, step := range []struct {
		key  ui.Key
		want int
		name string
	}{{ui.KeyRight, 1, "Agents"}, {ui.KeyEnd, 2, "Logs"}, {ui.KeyRight, 0, "Appearance"}, {ui.KeyLeft, 2, "Logs"}, {ui.KeyHome, 0, "Appearance"}} {
		press(tt, step.key)
		if chosen.Peek() != step.want {
			t.Errorf("%v chose tab %d, want %d", step.key, chosen.Peek(), step.want)
		}
		wantFocus(t, tt, step.name, fmt.Sprintf("key %v", step.key))
	}
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "After", "Tab")
}

func TestToggleGroup(t *testing.T) {
	chosen := ui.NewSignal(0)
	tt := newTester(t, func() {
		Button(Primary, ButtonMd, "", "Before", nil)
		ToggleGroup(chosen, "Theme", []ToggleItem{{Label: "Light"}, {Label: "Dark"}, {Label: "System"}})
		Button(Primary, ButtonMd, "", "After", nil)
	})
	focus(t, tt, "Before")
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "Light", "Tab")
	press(tt, ui.KeyLeft)
	wantFocus(t, tt, "Light", "Left of the first")
	press(tt, ui.KeyRight)
	wantFocus(t, tt, "Dark", "Right")
	if chosen.Peek() != 0 {
		t.Error("an arrow chose")
	}
	press(tt, ui.KeySpace)
	if chosen.Peek() != 1 {
		t.Error("Space did not choose")
	}
	press(tt, ui.KeySpace)
	if chosen.Peek() != 1 {
		t.Error("the choice was emptied")
	}
	press(tt, ui.KeyRight, ui.KeyRight)
	wantFocus(t, tt, "System", "Right past the last")
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "After", "Tab, which the group takes once")
	shiftTab(tt)
	wantFocus(t, tt, "System", "Shift+Tab")
}

func TestCheckboxAndSwitch(t *testing.T) {
	box, on := ui.NewSignal(false), ui.NewSignal(false)
	all := ui.NewSignal(ui.CheckMixed)
	tt := newTester(t, func() {
		Checkbox(box, "Include", CheckOptions{})
		Switch(on, "Autostart")
		CheckboxMixed(all, "All", CheckOptions{})
	})
	for name, state := range map[string]*ui.Signal[bool]{"Include": box, "Autostart": on} {
		focus(t, tt, name)
		press(tt, ui.KeyEnter)
		if state.Peek() {
			t.Errorf("Enter toggled %s", name)
		}
		press(tt, ui.KeySpace)
		if !state.Peek() {
			t.Errorf("Space did not toggle %s", name)
		}
	}
	if info, ok := tt.AccessByRole(ui.RoleCheckBox, "All"); !ok || !info.Mixed {
		t.Errorf("the mixed box reads %+v", info)
	}
	focus(t, tt, "All")
	press(tt, ui.KeySpace)
	if all.Peek() != ui.CheckOn {
		t.Error("Space did not check a mixed box")
	}
	if info, ok := tt.AccessByRole(ui.RoleSwitch, "Autostart"); !ok || !info.Checked {
		t.Errorf("the switch reads %+v", info)
	}
}

func TestListBoxMultiple(t *testing.T) {
	chosen := ui.NewSignalFunc[[]string](nil, nil)
	tt := newTester(t, func() {
		Button(Primary, ButtonMd, "", "Before", nil)
		ListBox("Agents", []Option{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}, {ID: "c", Label: "C"}}, chosen, true)
		Button(Primary, ButtonMd, "", "After", nil)
	})
	want := func(ids []string, after string) {
		t.Helper()
		if !slices.Equal(chosen.Peek(), ids) {
			t.Errorf("after %s %v is chosen, want %v", after, chosen.Peek(), ids)
		}
	}
	focus(t, tt, "Before")
	press(tt, ui.KeyTab, ui.KeyUp)
	wantFocus(t, tt, "A", "Up at the first")
	press(tt, ui.KeyDown)
	want(nil, "an arrow")
	press(tt, ui.KeySpace)
	press(tt, ui.KeyDown, ui.KeyDown)
	wantFocus(t, tt, "C", "Down past the last")
	press(tt, ui.KeyEnter)
	want([]string{"b", "c"}, "Space and Enter")
	if info, _ := tt.AccessNamed("B"); !info.Selected {
		t.Error("a chosen option does not read selected")
	}
	press(tt, ui.KeyHome)
	wantFocus(t, tt, "A", "Home")
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "After", "Tab, which the list takes once")
	shiftTab(tt)
	wantFocus(t, tt, "A", "Shift+Tab")
	press(tt, ui.KeyEscape)
	want(nil, "Escape")
}

func TestTagGroup(t *testing.T) {
	chosen := ui.NewSignalFunc([]string{"b"}, nil)
	tt := newTester(t, func() {
		Button(Primary, ButtonMd, "", "Before", nil)
		TagGroup("Tags", []Option{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}, chosen, false, false)
	})
	focus(t, tt, "Before")
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "B", "Tab, which enters at the chosen tag")
	press(tt, ui.KeyLeft, ui.KeyEnter)
	if !slices.Equal(chosen.Peek(), []string{"a"}) {
		t.Errorf("chosen %v, want a alone", chosen.Peek())
	}
}

func TestAccordionAndDisclosure(t *testing.T) {
	env, headers, more := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	tt := newTester(t, func() {
		body := func(text string) func() { return func() { ui.Text(text) } }
		AccordionGroup([]FoldItem{
			{Title: "Environment", Open: env, Body: body("variables")},
			{Title: "Headers", Open: headers, Body: body("headers")},
		})
		Disclosure("Advanced", more, body("timeout"))
	})
	focus(t, tt, "Environment")
	press(tt, ui.KeyDown)
	wantFocus(t, tt, "Environment", "Down, which does nothing")
	press(tt, ui.KeyEnter)
	if !env.Peek() || !tt.HasText("variables") {
		t.Error("Enter did not open the section")
	}
	press(tt, ui.KeySpace)
	if env.Peek() || tt.HasText("variables") {
		t.Error("Space did not close the section")
	}
	press(tt, ui.KeyTab)
	wantFocus(t, tt, "Headers", "Tab")
	press(tt, ui.KeyTab, ui.KeyEnter)
	if !more.Peek() || !tt.HasText("timeout") {
		t.Error("Enter did not open the disclosure")
	}
}

func TestSearchField(t *testing.T) {
	query := ui.NewSignal("")
	tt := newTester(t, func() { ui.Row().Children(func() { SearchField(query, "Search") }) })
	focus(t, tt, "Search")
	tt.Type("doc")
	press(tt, ui.KeyEscape)
	if query.Peek() != "" {
		t.Errorf("Escape left %q", query.Peek())
	}
	tt.Type("pdf")
	tt.Advance(time.Second)
	if err := tt.Click("Clear search"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if query.Peek() != "" {
		t.Errorf("the clear button left %q", query.Peek())
	}
	wantFocus(t, tt, "Search", "clearing")
	if exists(tt, "Clear search") {
		t.Error("an empty field still has a clear button")
	}
}

// An input method's text is in the field while composed and in the value once
// committed, in every kind of text input.
func TestComposition(t *testing.T) {
	input, area, search := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal("")
	var field *ui.TextInputElement
	tt := newTester(t, func() {
		field = Input(input, false)
		field.Label("Input")
		TextArea(area, 3, false).Label("Area")
		ui.Row().Children(func() { SearchField(search, "Search") })
	})
	for name, value := range map[string]*ui.Signal[string]{"Input": input, "Area": area, "Search": search} {
		focus(t, tt, name)
		tt.Compose("ㄋㄧˇ", 3)
		tt.Advance(time.Second)
		if value.Peek() != "" {
			t.Errorf("%s holds %q while composing", name, value.Peek())
		}
		if name == "Input" && !field.Composing() {
			t.Error("the input is not composing")
		}
		tt.Type("你")
		tt.Advance(time.Second)
		if value.Peek() != "你" {
			t.Errorf("%s committed %q, want 你", name, value.Peek())
		}
	}
}

func TestFieldAccessibility(t *testing.T) {
	name := ui.NewSignal("")
	tt := newTester(t, func() {
		Field("Name", FieldOptions{Error: func() string {
			if name.Get() == "" {
				return "Name is required"
			}
			return ""
		}, Description: "Shown in the list"}, func() ui.Element { return Input(name, false).Element })
	})
	info, ok := tt.AccessByRole(ui.RoleTextField, "Name")
	if !ok || !info.Invalid || !slices.Equal(info.ErrorMessage, []string{"Name is required"}) {
		t.Fatalf("an empty required field reads %+v", info)
	}
	// "Name" is the label's text too, so the input is reached by Tab.
	press(tt, ui.KeyTab)
	tt.Type("x")
	tt.Advance(time.Second)
	info, _ = tt.AccessByRole(ui.RoleTextField, "Name")
	if info.Invalid || info.Description != "Shown in the list" {
		t.Errorf("a filled field reads %+v", info)
	}
}

func TestPendingButton(t *testing.T) {
	pending, clicks := ui.NewSignal(false), 0
	tt := newTester(t, func() {
		PendingButton(Primary, ButtonMd, "", "Save", pending.Get, func() { clicks++; pending.Set(true) })
	})
	focus(t, tt, "Save")
	press(tt, ui.KeyEnter, ui.KeyEnter)
	if clicks != 1 {
		t.Errorf("clicked %d times", clicks)
	}
	wantFocus(t, tt, "Save", "pressing")
	if info, _ := tt.AccessNamed("Save"); !info.Disabled {
		t.Error("a pending button does not read disabled")
	}
}

func TestKeyValueEditor(t *testing.T) {
	m := NewKeyValues()
	tt := newTester(t, func() {
		KeyValueEditor(m, KeyValueOptions{Key: "Key", Value: "Value", Remove: "Remove", Add: "Add pair"})
	})
	if info, _ := tt.AccessNamed("Remove"); !info.Disabled {
		t.Error("the empty row can be removed")
	}
	focus(t, tt, "Key")
	tt.Type("TOKEN")
	tt.Advance(time.Second)
	// The row typed in stays, with the focus and the caret.
	wantFocus(t, tt, "Key", "typing")
	press(tt, ui.KeyTab)
	tt.Type("secret")
	tt.Advance(time.Second)
	if got := m.Pairs(); !slices.Equal(got, []Pair{{"TOKEN", "secret"}}) {
		t.Fatalf("pairs %v", got)
	}
	focus(t, tt, "Add pair")
	press(tt, ui.KeyEnter)
	if got := m.Pairs(); len(got) != 2 {
		t.Fatalf("pairs %v after Add", got)
	}
	focus(t, tt, "Remove")
	press(tt, ui.KeyEnter)
	if got := m.Pairs(); !slices.Equal(got, []Pair{{}}) {
		t.Errorf("pairs %v after removing the first", got)
	}
	m.Set()
	tt.Advance(time.Second)
	focus(t, tt, "Add pair")
	press(tt, ui.KeyEnter)
	if got := m.Pairs(); !slices.Equal(got, []Pair{{}}) {
		t.Errorf("pairs %v after adding to none", got)
	}
}

func TestErrorState(t *testing.T) {
	retried := false
	tt := newTester(t, func() {
		ErrorState(ErrorLabels{Title: "Broken", Retry: "Retry", Details: "Details"}, "boom", func() { retried = true })
	})
	if tt.HasText("boom") {
		t.Error("the message shows before it is asked for")
	}
	focus(t, tt, "Retry")
	press(tt, ui.KeyEnter)
	press(tt, ui.KeyTab, ui.KeyEnter)
	if !retried || !tt.HasText("boom") {
		t.Errorf("retried %v, message shown %v", retried, tt.HasText("boom"))
	}
}

func TestToast(t *testing.T) {
	tt := newTester(t, func() {
		c := ui.Current()
		Toasts("Close toast")
		Button(Primary, ButtonMd, "", "Fail", func() { Toast(c, StatusDanger, "Failed") })
	})
	focus(t, tt, "Fail")
	press(tt, ui.KeyEnter)
	if _, ok := tt.AccessByRole(ui.RoleStatus, "Failed"); !ok {
		t.Fatal("no toast")
	}
	wantFocus(t, tt, "Fail", "the toast, which takes no focus")
	tt.Advance(5 * time.Second)
	tt.Advance(time.Second)
	if exists(tt, "Failed") {
		t.Error("the toast is still there after 4s")
	}
}
