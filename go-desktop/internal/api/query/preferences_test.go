package query

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/store"
)

func TestAPreferenceThatWasNotReadIsNotWritten(t *testing.T) {
	// Every member has a shape its reader refuses.
	const damaged = `{"starredSkills":{"a":1},"starredMcps":7,"sidebarItems":"x","integrationPreferences":[1],"skillTags":[2]}`
	path := filepath.Join(t.TempDir(), "store.json")
	if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _, _ := testClient(t)
	s := store.Open(path)
	failed(t, c, StarredSkills(s))
	failed(t, c, StarredMCPs(s))
	failed(t, c, SidebarItems(s))
	failed(t, c, IntegrationPreferences(s))
	failed(t, c, SkillTags(s))
	for name, err := range map[string]error{
		"starredSkills":          c.ToggleSkillStar(s, "x"),
		"starredMcps":            c.ToggleMCPStar(s, "x"),
		"sidebar":                c.ChangeSidebar(s, func([]logic.SidebarItem) []logic.SidebarItem { return logic.DefaultSidebarItems() }),
		"integrationPreferences": c.SetCodeEditor(s, "zed"),
		"skillTags":              c.ApplyTag(s, []string{"x"}, "add", "t"),
	} {
		var unread *logic.PreferenceNotReadError
		if !errors.As(err, &unread) || unread.Preference != name {
			t.Errorf("%s: %v", name, err)
		}
	}
	if b, _ := os.ReadFile(path); string(b) != damaged {
		t.Errorf("written over: %s", b)
	}
}

func failed[T any](t *testing.T, c *Client, o Options[T]) {
	t.Helper()
	seen := Observe(c, o)
	eventually(t, func() bool { return seen.State().Err != nil }, "the read did not fail")
}

func read[T any](t *testing.T, c *Client, o Options[T]) *Observer[T] {
	t.Helper()
	seen := Observe(c, o)
	eventually(t, func() bool { return seen.State().HasData }, "no data")
	return seen
}

func TestPreferenceChangesShowAndSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "store.json") // nothing saved yet
	c, _, _ := testClient(t)
	s := store.Open(path)
	stars, mcps := read(t, c, StarredSkills(s)), read(t, c, StarredMCPs(s))
	sidebar, editor, tags := read(t, c, SidebarItems(s)), read(t, c, IntegrationPreferences(s)), read(t, c, SkillTags(s))

	// Clicks at the same time must not lose one another.
	names := []string{"a", "b", "c", "d", "e"}
	done := make(chan error)
	for _, name := range names {
		go func() { done <- c.ToggleSkillStar(s, name) }()
	}
	for range names {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	up := func(v []logic.SidebarItem) []logic.SidebarItem { return logic.MoveSidebarItem(v, "skills", "up") }
	if err := errors.Join(c.ToggleSkillStar(s, "a"), c.ToggleMCPStar(s, "m"), c.ChangeSidebar(s, up),
		c.SetCodeEditor(s, "zed"), c.ApplyTag(s, []string{"x"}, "add", "t"), c.ApplyTag(s, []string{"x"}, "add", " ")); err != nil {
		t.Fatal(err)
	}
	savedStars, _ := s.StarredSkills()
	if got := slices.Sorted(slices.Values(savedStars)); !slices.Equal(got, names[1:]) || !slices.Equal(stars.State().Data, savedStars) {
		t.Errorf("saved %v, shown %v", got, stars.State().Data)
	}
	savedMCPs, _ := s.StarredMCPs()
	savedSidebar, _ := s.SidebarItems()
	savedEditor, _ := s.IntegrationPreferences()
	savedTags, _ := s.SkillTags()
	for _, pair := range [][2]any{
		{savedMCPs, []string{"m"}}, {mcps.State().Data, savedMCPs},
		{savedSidebar[1].ID, "skills"}, {sidebar.State().Data, savedSidebar},
		{savedEditor.CodeEditor, "zed"}, {editor.State().Data, savedEditor},
		{savedTags, logic.SkillTags{"x": {"t"}}}, {tags.State().Data, savedTags},
	} {
		if !reflect.DeepEqual(pair[0], pair[1]) {
			t.Errorf("%v, want %v", pair[0], pair[1])
		}
	}

	// A file that can no longer be saved to puts the old value back on screen.
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.ToggleMCPStar(s, "n"); err == nil || !slices.Equal(mcps.State().Data, []string{"m"}) {
		t.Errorf("%v, shown %v", err, mcps.State().Data)
	}
}

func TestComingBackOnline(t *testing.T) {
	c, k, _ := testClient(t)
	stale, fresh, held := &source{}, &source{}, &source{}
	a := Observe(c, Options[int]{Key: Key{"q", "stale"}, Fetch: stale.fetch, StaleTime: time.Minute})
	b := Observe(c, Options[int]{Key: Key{"q", "fresh"}, Fetch: fresh.fetch, StaleTime: time.Hour})
	first := Observe(c, Options[int]{Key: Key{"q", "held"}, Fetch: held.fetch})
	stale.answer(t, 1, nil)
	fresh.answer(t, 1, nil)
	held.answer(t, 1, nil)
	got(t, a, 1)
	got(t, b, 1)
	got(t, first, 1)
	Observe(c, Options[int]{Key: Key{"q", "held"}, Fetch: held.fetch, Disabled: true})
	first.Close()

	k.pass(2 * time.Minute)
	c.SetOnline(true) // was never offline
	c.SetOnline(false)
	select {
	case <-c.RefetchAfterWrite(Key{"q", "held"}):
	case <-time.After(2 * time.Second):
		t.Fatal("a held back query was asked for while offline")
	}
	if stale.count() != 1 || held.count() != 1 {
		t.Fatalf("asked while offline: %d, %d", stale.count(), held.count())
	}
	c.SetOnline(true)
	stale.answer(t, 2, nil)
	got(t, a, 2)
	if fresh.count() != 1 || held.count() != 1 {
		t.Errorf("fresh %d, held back %d", fresh.count(), held.count())
	}
	drained := c.RefetchAfterWrite(Key{"q", "held"})
	held.answer(t, 2, nil)
	<-drained
}

func TestConnectionWritesRefetchTheList(t *testing.T) {
	c, _, _ := testClient(t)
	s := store.Open(filepath.Join(t.TempDir(), "store.json"))
	seen := read(t, c, Connections(s))
	listed := func(labels ...string) {
		t.Helper()
		c.ConnectionsChanged()
		eventually(t, func() bool {
			var got []string
			for _, v := range seen.State().Data {
				got = append(got, v.Label)
			}
			return slices.Equal(got, labels)
		}, "the list was not read again")
	}
	added, err := s.AddConnection(logic.Connection{Label: "a", SSHTarget: "h"})
	if err != nil {
		t.Fatal(err)
	}
	listed("a")
	added.Label = "b"
	if err := s.UpdateConnection(added); err != nil {
		t.Fatal(err)
	}
	listed("b")
	if err := s.RemoveConnection(added.ID); err != nil {
		t.Fatal(err)
	}
	listed()
}
