package query

// The preferences a screen reads through the cache, and the hooks that change
// them: use-favorites, use-sidebar-navigation, use-integrations, use-skill-tags
// and use-projects.

import (
	"context"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/store"
)

func stored[T any](key Key, read func() (T, error)) Options[T] {
	return simple(key, 0, func(context.Context) (T, error) { return read() })
}

func StarredSkills(s *store.Store) Options[[]string] {
	return stored(Key{"starredSkills"}, s.StarredSkills)
}

func StarredMCPs(s *store.Store) Options[[]string] {
	return stored(Key{"starredMcps"}, s.StarredMCPs)
}

func SidebarItems(s *store.Store) Options[[]logic.SidebarItem] {
	return stored(Key{"sidebar-navigation"}, s.SidebarItems)
}

func IntegrationPreferences(s *store.Store) Options[logic.IntegrationPreferences] {
	return stored(Key{"integration-preferences"}, s.IntegrationPreferences)
}

func SkillTags(s *store.Store) Options[logic.SkillTags] {
	return stored(Key{"skillTags"}, s.SkillTags)
}

func Projects(s *store.Store, connectionID string) Options[[]logic.Project] {
	return stored(Key{"projects", connectionID}, func() ([]logic.Project, error) { return s.Projects(connectionID) })
}

// Connections are the stored remotes; logic.MergeConnections adds this machine.
func Connections(s *store.Store) Options[[]logic.Connection] {
	return stored(Key{"connections"}, s.Connections)
}

// ConnectionsChanged follows adding, updating and removing a connection.
func (c *Client) ConnectionsChanged() { c.Invalidate(Key{"connections"}, true) }

// ProjectsChanged follows adding and removing a project.
func (c *Client) ProjectsChanged(connectionID string) {
	c.Invalidate(Key{"projects", connectionID}, true)
}

// changePreference applies change to the value last read, shows it at once and
// saves it. Without a successful read nothing is shown or written.
func changePreference[T any](c *Client, key Key, name string, save func(T) error, change func(T) T) error {
	c.prefs.Lock()
	defer c.prefs.Unlock()
	c.mu.Lock()
	var s State[T]
	if e := c.entries[id(key)]; e != nil {
		s = stateOf[T](e)
	}
	c.mu.Unlock()
	// The store's own reads answer the fallback when nothing was saved.
	previous, ok := logic.PreferenceWriteBasis(s.HasData && s.Err == nil, &s.Data, s.Data)
	if !ok {
		return &logic.PreferenceNotReadError{Preference: name}
	}
	show := func(v T) { Edit(c, key, func(T) T { return v }) }
	return logic.WritePreference(previous, change(previous), show, save)
}

func (c *Client) ToggleSkillStar(s *store.Store, name string) error {
	return changePreference(c, Key{"starredSkills"}, "starredSkills", s.SetStarredSkills, func(v []string) []string {
		return logic.ToggleSelection(v, name)
	})
}

func (c *Client) ToggleMCPStar(s *store.Store, mergeKey string) error {
	return changePreference(c, Key{"starredMcps"}, "starredMcps", s.SetStarredMCPs, func(v []string) []string {
		return logic.ToggleSelection(v, mergeKey)
	})
}

// ChangeSidebar takes logic.SetSidebarVisibility, logic.MoveSidebarItem or, to
// reset, logic.DefaultSidebarItems.
func (c *Client) ChangeSidebar(s *store.Store, change func([]logic.SidebarItem) []logic.SidebarItem) error {
	return changePreference(c, Key{"sidebar-navigation"}, "sidebar", s.SaveSidebarItems, change)
}

// SetCodeEditor chooses the editor files open in, "" for the first installed.
func (c *Client) SetCodeEditor(s *store.Store, editor string) error {
	return changePreference(c, Key{"integration-preferences"}, "integrationPreferences", s.SaveIntegrationPreferences,
		func(p logic.IntegrationPreferences) logic.IntegrationPreferences {
			p.CodeEditor = editor
			return p
		})
}

// ApplyTag adds or removes ("add", "remove") a tag on names. The React hook has
// no guard against a failed read here and would save over every tag.
func (c *Client) ApplyTag(s *store.Store, names []string, op, tag string) error {
	if _, ok := logic.ApplyTagOp(nil, names, op, tag); !ok {
		return nil
	}
	return changePreference(c, Key{"skillTags"}, "skillTags", s.SetSkillTags, func(tags logic.SkillTags) logic.SkillTags {
		next, _ := logic.ApplyTagOp(tags, names, op, tag)
		return next
	})
}
