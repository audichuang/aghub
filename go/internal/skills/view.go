package skills

import (
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

// View is the wire form of a skill, shared by `get`, `describe` and the
// installers. SharedWith and AlreadyInstalled are set by installs only.
type View struct {
	Name          string              `json:"name"`
	Enabled       bool                `json:"enabled"`
	SourcePath    *string             `json:"source_path"`
	CanonicalPath *string             `json:"canonical_path,omitempty"`
	Description   *string             `json:"description"`
	Author        *string             `json:"author"`
	Version       *string             `json:"version"`
	Tools         []string            `json:"tools"`
	Source        *model.ConfigSource `json:"source,omitempty"`
	Agent         model.AgentType     `json:"agent,omitempty"`
	// SharedWith lists the agents that get the skill through the same directory.
	SharedWith       []model.AgentType `json:"shared_with"`
	AlreadyInstalled bool              `json:"already_installed"`
}

// NewView is the view of a skill as read; agent is "" outside cross-agent
// listings.
func NewView(s model.Skill, agent model.AgentType) View {
	tools := s.Tools
	if tools == nil {
		tools = []string{}
	}
	return View{
		Name: s.Name, Enabled: s.Enabled,
		SourcePath: spelledPath(s.SourcePath, paths.Shown), CanonicalPath: spelledPath(s.CanonicalPath, paths.Shown),
		Description: s.Description, Author: s.Author, Version: s.Version, Tools: tools,
		Source: s.Source, Agent: agent, SharedWith: []model.AgentType{},
	}
}

func spelledPath(path *string, spell func(string) string) *string {
	if path == nil {
		return nil
	}
	out := spell(*path)
	return &out
}

// View is what an install answers. Like Rust it names a new Master by its full
// path, and only a skill it found listed already relative to the home.
func (i Installed) View() View {
	v := NewView(i.Skill, "")
	if !i.listed {
		v.SourcePath, v.CanonicalPath = spelledPath(i.Skill.SourcePath, paths.Native), spelledPath(i.Skill.CanonicalPath, paths.Native)
	}
	v.AlreadyInstalled = i.AlreadyInstalled
	return v
}
