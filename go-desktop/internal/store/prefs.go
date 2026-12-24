package store

// The members of store.json, as crates/desktop/src/lib/store reads and writes
// them.

import (
	"context"
	"encoding/json"
	"slices"
	"uuid"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

// version is CURRENT_VERSION of lib/store/types.ts.
const version = 7

// takeOverWebStorage copies theme and language from the Tauri webview into the
// file, once: a member already there is the user's later choice.
func (s *Store) takeOverWebStorage(doc document) (bool, error) {
	missing := slices.DeleteFunc(slices.Clone(webKeys), func(k string) bool { _, ok := doc[k]; return ok })
	if s.webStorage == nil || len(missing) == 0 {
		return false, nil
	}
	found, changed := s.webStorage(), false
	for _, key := range missing {
		if v := found[key]; v != "" {
			if err := put(doc, key, v); err != nil {
				return false, err
			}
			changed = true
		}
	}
	return changed, nil
}

// Migrate brings the file to the current version, as the app does at start, and
// takes over what the Tauri build kept outside it.
func (s *Store) Migrate() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.read()
	if err != nil {
		return err
	}
	var from float64
	if _, err := lookup(doc, "version", &from); err != nil {
		return err
	}
	taken, err := s.takeOverWebStorage(doc)
	if err != nil {
		return err
	}
	if from == version {
		if taken {
			return s.write(doc)
		}
		return nil
	}
	steps := []func() error{
		func() error { return put(doc, "projects", []any{}) },
		func() error { return put(doc, "disabledAgents", []any{}) },
		func() error { return put(doc, "integrationPreferences", struct{}{}) },
		func() error {
			if err := put(doc, "starredSkills", []any{}); err != nil {
				return err
			}
			return put(doc, "starredMcps", []any{})
		},
		func() error { return put(doc, "onboardingProgress", logic.OnboardingProgress{}) },
		func() error { return put(doc, "sidebarItems", logic.DefaultSidebarItems()) },
		func() error {
			// Kept raw: only the removed "sources" entry is touched.
			var items []json.RawMessage
			if ok, err := lookup(doc, "sidebarItems", &items); !ok || err != nil {
				return err
			}
			return put(doc, "sidebarItems", without(items, "sources"))
		},
	}
	for i, step := range steps {
		if from < float64(i+1) {
			if err := step(); err != nil {
				return err
			}
		}
	}
	if err := put(doc, "version", version); err != nil {
		return err
	}
	return s.write(doc)
}

func idOf(entry json.RawMessage) string {
	var v struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(entry, &v) // an entry of another shape has no id
	return v.ID
}

// without keeps the other entries byte for byte, members unknown here included.
func without(entries []json.RawMessage, id string) []json.RawMessage {
	return slices.DeleteFunc(append([]json.RawMessage{}, entries...), func(e json.RawMessage) bool { return idOf(e) == id })
}

func read[T any](s *Store, key string, fallback T) (T, error) {
	var v T
	ok, err := s.Get(key, &v)
	if err != nil || !ok {
		return fallback, err
	}
	return v, nil
}

// edit changes a list member in place of its raw entries.
func (s *Store) edit(key string, change func([]json.RawMessage) ([]json.RawMessage, error)) error {
	return s.update(func(doc document) error {
		entries := []json.RawMessage{}
		if _, err := lookup(doc, key, &entries); err != nil {
			return err
		}
		next, err := change(entries)
		if err != nil {
			return err
		}
		return put(doc, key, next)
	})
}

func appendEntry(entries []json.RawMessage, v any) ([]json.RawMessage, error) {
	b, err := json.Marshal(v)
	return append(entries, b), err
}

// Projects of one connection, logic.LocalConnectionID for this machine.
func (s *Store) Projects(connectionID string) ([]logic.Project, error) {
	return read(s, logic.ProjectsKey(connectionID), []logic.Project{})
}

func (s *Store) AddProject(connectionID, name, path string) (logic.Project, error) {
	p := logic.Project{Name: name, Path: path, ID: uuid.New().String()}
	return p, s.edit(logic.ProjectsKey(connectionID), func(e []json.RawMessage) ([]json.RawMessage, error) {
		return appendEntry(e, p)
	})
}

func (s *Store) RemoveProject(connectionID, id string) error {
	return s.edit(logic.ProjectsKey(connectionID), func(e []json.RawMessage) ([]json.RawMessage, error) {
		return without(e, id), nil
	})
}

// Connections are the stored remotes; the local one is never stored.
func (s *Store) Connections() ([]logic.Connection, error) {
	return read(s, "connections", []logic.Connection{})
}

// AddConnection stores c under a new id.
func (s *Store) AddConnection(c logic.Connection) (logic.Connection, error) {
	c.ID = uuid.New().String()
	return c, s.edit("connections", func(e []json.RawMessage) ([]json.RawMessage, error) {
		return appendEntry(e, c)
	})
}

func (s *Store) UpdateConnection(c logic.Connection) error {
	return s.edit("connections", func(e []json.RawMessage) ([]json.RawMessage, error) {
		b, err := json.Marshal(c)
		for i := range e {
			if idOf(e[i]) == c.ID {
				e[i] = b
			}
		}
		return e, err
	})
}

func (s *Store) RemoveConnection(id string) error {
	return s.edit("connections", func(e []json.RawMessage) ([]json.RawMessage, error) {
		return without(e, id), nil
	})
}

// LegacyDisabledAgents is the selection kept here before the server owned it:
// the connection's own, else this machine's, nil for none saved.
func (s *Store) LegacyDisabledAgents(connectionID string) ([]string, error) {
	own, err := read[[]string](s, logic.DisabledAgentsKey(connectionID), nil)
	if err != nil {
		return nil, err
	}
	local, err := read[[]string](s, logic.DisabledAgentsKey(logic.LocalConnectionID), nil)
	if err != nil {
		return nil, err
	}
	return logic.ResolveLegacyDisabledAgents(own, local), nil
}

// DisabledAgentsSource joins the server's selection and the one kept here, for
// logic.LoadDisabledAgents and logic.SetAgentDisabled.
func (s *Store) DisabledAgentsSource(ctx context.Context, a *api.Client, connectionID string, known, available []string) logic.DisabledAgentsSource {
	return logic.DisabledAgentsSource{
		Read: func() (*logic.ServerSelection, error) {
			d, err := a.DisabledAgents(ctx)
			if api.IsStatus(err, 404) {
				return nil, nil
			}
			return &logic.ServerSelection{Agents: d.Agents, Configured: d.Configured}, err
		},
		Write: func(agents []string) ([]string, error) {
			d, err := a.SetDisabledAgents(ctx, agents)
			return d.Agents, err
		},
		Legacy:     func() ([]string, error) { return s.LegacyDisabledAgents(connectionID) },
		SaveLegacy: func(agents []string) error { return s.SetLegacyDisabledAgents(connectionID, agents) },
		Known:      known,
		Available:  available,
	}
}

func (s *Store) SetLegacyDisabledAgents(connectionID string, agents []string) error {
	return s.Set(logic.DisabledAgentsKey(connectionID), append([]string{}, agents...))
}

func (s *Store) IntegrationPreferences() (logic.IntegrationPreferences, error) {
	return read(s, "integrationPreferences", logic.IntegrationPreferences{})
}

// SaveIntegrationPreferences keeps the members it does not know.
func (s *Store) SaveIntegrationPreferences(p logic.IntegrationPreferences) error {
	return s.update(func(doc document) error {
		all := document{}
		if _, err := lookup(doc, "integrationPreferences", &all); err != nil {
			return err
		}
		if p.CodeEditor == "" {
			delete(all, "codeEditor")
		} else if err := put(all, "codeEditor", p.CodeEditor); err != nil {
			return err
		}
		return put(doc, "integrationPreferences", all)
	})
}

func (s *Store) StarredSkills() ([]string, error) { return read(s, "starredSkills", []string{}) }

func (s *Store) SetStarredSkills(v []string) error {
	return s.Set("starredSkills", append([]string{}, v...))
}

func (s *Store) StarredMCPs() ([]string, error) { return read(s, "starredMcps", []string{}) }

func (s *Store) SetStarredMCPs(v []string) error {
	return s.Set("starredMcps", append([]string{}, v...))
}

func (s *Store) OnboardingProgress() (logic.OnboardingProgress, error) {
	return read(s, "onboardingProgress", logic.OnboardingProgress{})
}

func (s *Store) SaveOnboardingProgress(p logic.OnboardingProgress) error {
	return s.Set("onboardingProgress", p)
}

// SidebarItems is the user's order and visibility, every item listed.
func (s *Store) SidebarItems() ([]logic.SidebarItem, error) {
	items, err := read[[]logic.SidebarItem](s, "sidebarItems", nil)
	return logic.NormalizeSidebarItems(items), err
}

func (s *Store) SaveSidebarItems(items []logic.SidebarItem) error {
	return s.Set("sidebarItems", logic.NormalizeSidebarItems(items))
}

func (s *Store) SkillTags() (logic.SkillTags, error) {
	return read(s, "skillTags", logic.SkillTags{})
}

func (s *Store) SetSkillTags(tags logic.SkillTags) error { return s.Set("skillTags", tags) }

// AghubCLIPath is "" to find aghub-cli on PATH.
func (s *Store) AghubCLIPath() (string, error) { return read(s, "aghubCliPath", "") }

func (s *Store) SetAghubCLIPath(path string) error {
	if path == "" {
		return s.Delete("aghubCliPath")
	}
	return s.Set("aghubCliPath", path)
}

// LogConfig is read by the shell before the window exists.
type LogConfig struct {
	MaxFileSizeMB uint32 `json:"max_file_size_mb"`
	MaxArchives   uint32 `json:"max_archives"`
}

func (s *Store) LogConfig() (LogConfig, error) {
	return read(s, "logConfig", LogConfig{MaxFileSizeMB: 10, MaxArchives: 5})
}

func (s *Store) SetLogConfig(c LogConfig) error { return s.Set("logConfig", c) }

// Theme and Language are members of this build's own, which the Tauri build
// ignores; Migrate fills them from its webview. "" means follow the system.
func (s *Store) Theme() (string, error)    { return read(s, "theme", "") }
func (s *Store) SetTheme(v string) error   { return s.Set("theme", v) }
func (s *Store) Language() (string, error) { return read(s, "language", "") }
func (s *Store) SetLanguage(v string) error {
	return s.Set("language", v)
}

// GetItem and SetItem are the localStorage of logic.ClaimCredentialSpeedHint.
func (s *Store) GetItem(key string) (string, bool, error) {
	var v string
	ok, err := s.Get(key, &v)
	return v, ok, err
}

func (s *Store) SetItem(key, value string) error { return s.Set(key, value) }
