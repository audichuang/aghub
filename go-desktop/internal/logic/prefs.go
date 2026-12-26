package logic

// The shapes store.json keeps and the rules around them: lib/store/*.ts,
// lib/sidebar-navigation.ts, hooks/use-sidebar-navigation.ts.

import (
	"encoding/json"
	"slices"
	"strings"
)

// Project is a directory the user added.
type Project struct {
	Name string `json:"name"`
	Path string `json:"path"`
	ID   string `json:"id"`
}

type IntegrationPreferences struct {
	CodeEditor string `json:"codeEditor,omitzero"`
}

type CompletedTours struct {
	ProductMap      bool `json:"productMap"`
	ProjectWorkflow bool `json:"projectWorkflow"`
}

// OnboardingProgress reads a missing member as false.
type OnboardingProgress struct {
	HasSeenWelcome bool           `json:"hasSeenWelcome"`
	CompletedTours CompletedTours `json:"completedTours"`
}

// SidebarItem is one entry of the sidebar as the user ordered it.
type SidebarItem struct {
	ID      string `json:"id"`
	Visible bool   `json:"visible"`
}

// UnmarshalJSON reads a missing or non-boolean visible as true.
func (s *SidebarItem) UnmarshalJSON(b []byte) error {
	var raw struct {
		ID      any `json:"id"`
		Visible any `json:"visible"`
	}
	err := json.Unmarshal(b, &raw)
	s.ID, _ = raw.ID.(string)
	visible, ok := raw.Visible.(bool)
	s.Visible = visible || !ok
	return err
}

// SidebarEntry is what an item of the sidebar is, its icon apart.
type SidebarEntry struct {
	ID       string `json:"id"`
	LabelKey string `json:"labelKey"`
	Href     string `json:"href"`
	// Tour is the onboarding anchor, "" for none.
	Tour string `json:"tour,omitzero"`
}

// SidebarEntries lists every item in its default order.
var SidebarEntries = []SidebarEntry{
	{"mcp", "mcpServers", "/mcp", "nav-mcp"},
	{"inferenceProviders", "inferenceProviders", "/inference-providers", ""},
	{"skills", "skills", "/skills", "nav-skills"},
	{"coverage", "coverage", "/coverage", ""},
	{"skillsSh", "skillsSh", "/skills-sh", "nav-market"},
	{"subAgents", "subAgents", "/sub-agents", ""},
	{"plugins", "claudeCodePlugins", "/cc-plugins", ""},
}

func DefaultSidebarItems() []SidebarItem {
	return mapped(SidebarEntries, func(e SidebarEntry) SidebarItem { return SidebarItem{e.ID, true} })
}

func sidebarEntry(id string) (SidebarEntry, bool) {
	i := slices.IndexFunc(SidebarEntries, func(e SidebarEntry) bool { return e.ID == id })
	if i < 0 {
		return SidebarEntry{}, false
	}
	return SidebarEntries[i], true
}

// NormalizeSidebarItems drops unknown and repeated items and appends the
// missing ones.
func NormalizeSidebarItems(items []SidebarItem) []SidebarItem {
	out := []SidebarItem{}
	seen := map[string]bool{}
	for _, item := range slices.Concat(items, DefaultSidebarItems()) {
		if _, known := sidebarEntry(item.ID); known && !seen[item.ID] {
			seen[item.ID] = true
			out = append(out, item)
		}
	}
	return out
}

// ResolvedSidebarItem is an entry in the user's order.
type ResolvedSidebarItem struct {
	SidebarEntry
	Visible bool `json:"visible"`
}

func ResolveSidebarItems(items []SidebarItem) []ResolvedSidebarItem {
	return mapped(NormalizeSidebarItems(items), func(i SidebarItem) ResolvedSidebarItem {
		entry, _ := sidebarEntry(i.ID)
		return ResolvedSidebarItem{entry, i.Visible}
	})
}

// DefaultSidebarHref is the page the app opens on.
func DefaultSidebarHref(items []SidebarItem) string {
	for _, item := range NormalizeSidebarItems(items) {
		if item.Visible {
			entry, _ := sidebarEntry(item.ID)
			return entry.Href
		}
	}
	return "/settings"
}

func IsSidebarHrefActive(path, href string) bool {
	return path == href || strings.HasPrefix(path, href+"/")
}

// SetSidebarVisibility refuses to hide the last visible item.
func SetSidebarVisibility(items []SidebarItem, id string, visible bool) []SidebarItem {
	current := NormalizeSidebarItems(items)
	shown := filter(current, func(i SidebarItem) bool { return i.Visible })
	if !visible && len(shown) == 1 && shown[0].ID == id {
		return current
	}
	for i := range current {
		if current[i].ID == id {
			current[i].Visible = visible
		}
	}
	return current
}

// MoveSidebarItem moves an item one place, "up" or "down".
func MoveSidebarItem(items []SidebarItem, id, direction string) []SidebarItem {
	out := NormalizeSidebarItems(items)
	i := slices.IndexFunc(out, func(s SidebarItem) bool { return s.ID == id })
	j := i + 1
	if direction == "up" {
		j = i - 1
	}
	if i >= 0 && j >= 0 && j < len(out) {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// DisabledAgentsKey is where the selection of one connection was kept before the
// server owned it.
func DisabledAgentsKey(connectionID string) string {
	return connectionKey("disabledAgents", connectionID)
}

// ProjectsKey is where the projects of one connection are kept.
func ProjectsKey(connectionID string) string { return connectionKey("projects", connectionID) }

func connectionKey(base, connectionID string) string {
	if connectionID == LocalConnectionID {
		return base
	}
	return base + ":" + connectionID
}

// ResolveDisabledAgents falls back to Local's selection only when the
// connection never saved one: an empty list is a choice.
func ResolveDisabledAgents(own, local []string) []string {
	if own != nil {
		return own
	}
	if local != nil {
		return local
	}
	return []string{}
}

// ResolveLegacyDisabledAgents is nil when neither was ever saved, so that a
// server is not seeded with a choice nobody made.
func ResolveLegacyDisabledAgents(own, local []string) []string {
	if own == nil && local == nil {
		return nil
	}
	return ResolveDisabledAgents(own, local)
}

// DisabledAgentsSource is where the selection is read and saved.
type DisabledAgentsSource struct {
	// Read returns nil when the server has no such setting (an older remote).
	Read  func() (*ServerSelection, error)
	Write func(agents []string) ([]string, error)
	// Legacy is the pre-server selection, nil if never saved.
	Legacy           func() ([]string, error)
	SaveLegacy       func(agents []string) error
	Known, Available []string
}

type ServerSelection struct {
	Agents     []string `json:"agents"`
	Configured bool     `json:"configured"`
}

// LoadDisabledAgents is the effective selection, seeding a server that never had
// one.
func LoadDisabledAgents(s DisabledAgentsSource) ([]string, error) {
	stored, err := s.Read()
	if err != nil {
		return nil, err
	}
	if stored != nil && stored.Configured {
		return stored.Agents, nil
	}
	legacy, err := s.Legacy()
	if err != nil {
		return nil, err
	}
	if stored == nil {
		return ResolveDisabledAgents(legacy, nil), nil
	}
	if legacy == nil {
		return s.Write(filter(s.Known, func(id string) bool { return !slices.Contains(s.Available, id) }))
	}
	return s.Write(filter(legacy, func(id string) bool { return slices.Contains(s.Known, id) }))
}

// SetAgentDisabled turns one agent on or off, on the server when it has the
// setting.
func SetAgentDisabled(s DisabledAgentsSource, agent string, disabled bool) error {
	stored, err := s.Read()
	if err != nil {
		return err
	}
	if stored != nil {
		_, err = s.Write(ToggleDisabled(stored.Agents, agent, disabled))
		return err
	}
	legacy, err := s.Legacy()
	if err != nil {
		return err
	}
	return s.SaveLegacy(ToggleDisabled(legacy, agent, disabled))
}

// ToggleDisabled returns current with agent disabled or not.
func ToggleDisabled(current []string, agent string, disabled bool) []string {
	if disabled {
		return union(current, []string{agent})
	}
	return filter(current, func(id string) bool { return id != agent })
}

// SelectedEditor is the preferred editor, else the first installed one.
func SelectedEditor(preferred string, editors []EditorChoice) string {
	if preferred != "" {
		return preferred
	}
	for _, e := range editors {
		if e.Installed {
			return e.ID
		}
	}
	return ""
}

type EditorChoice struct {
	ID        string `json:"id"`
	Installed bool   `json:"installed"`
}
