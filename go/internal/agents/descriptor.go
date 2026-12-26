// Package agents is the single source of truth for where each agent keeps its
// config and what it can hold.
package agents

import (
	"os"
	"slices"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

// Format names the MCP config dialect. The parsers live elsewhere.
type Format string

const (
	JSONMap      Format = "json-map"
	OpenCodeJSON Format = "opencode-json"
	OpenClawJSON Format = "openclaw-json"
	CodexTOML    Format = "codex-toml"
	GrokTOML     Format = "grok-toml"
	MistralTOML  Format = "mistral-toml"
	HermesYAML   Format = "hermes-yaml"
)

// Toggle is how a json-map dialect stores enabled/disabled.
type Toggle int

const (
	ToggleNone     Toggle = iota
	ToggleEnabled         // ToggleKey: true means on
	ToggleDisabled        // ToggleKey: true means off
)

// Dialect is an MCP config format plus, for JSONMap only, its parameters.
type Dialect struct {
	Format Format

	ServerKey       string // dot-separated path to the server map
	TagKey          string // transport tag field
	StdioTag        string // "" = write no tag
	SSETag          string // "" = SSE cannot be expressed
	HTTPTag         string // "" = write no tag
	HTTPReadAliases []string
	URLKey          string
	LegacyURLKeys   []string
	HTTPURLKey      string // a separate key that means streamable HTTP
	EnvKey          string
	Toggle          Toggle
	ToggleKey       string
	// A remote entry without a tag is streamable HTTP; otherwise SSE is
	// inferred from the URL.
	UntypedStreamable bool
}

// SubAgentFormat is how sub-agent files are laid out.
type SubAgentFormat struct {
	TOML       bool   // Codex TOML instead of markdown with frontmatter
	Suffix     string // flat layout: <dir>/<name><Suffix>
	NestedFile string // nested layout: <dir>/<name>/<NestedFile>
}

// SubAgents describes an agent's sub-agent store.
type SubAgents struct {
	Format     SubAgentFormat
	GlobalDir  func() string
	ProjectDir func(root string) string
}

// GlobalSkills is the one slot written plus the other dirs also read.
type GlobalSkills struct {
	Write     func() string
	AlsoReads func() []string // may be nil
}

// ProjectSkills is GlobalSkills for a project root.
type ProjectSkills struct {
	Write     func(root string) string
	AlsoReads func(root string) []string // may be nil
}

// Descriptor declares one agent. A path func returning "" means no such path.
type Descriptor struct {
	ID          model.AgentType
	DisplayName string

	MCP            *Dialect // nil = no MCP I/O
	MCPGlobalPath  func() string
	MCPProjectPath func(root string) string
	DataDir        func() string // used for availability checks

	SkillsUniversal  bool // also reads $XDG_CONFIG_HOME/agents/skills
	MCPStdio         bool
	MCPRemote        bool
	MCPEnableDisable bool

	GlobalSkills  *GlobalSkills
	ProjectSkills *ProjectSkills
	SubAgents     *SubAgents

	CLIName        string
	ValidateArgs   []string
	ProjectMarkers []string
	SkillsCLIName  string // `npx skills add -a <name>`, "" = none
}

// Get returns the descriptor of a known agent.
func Get(id model.AgentType) *Descriptor {
	i := slices.IndexFunc(All, func(d *Descriptor) bool { return d.ID == id })
	if i < 0 {
		panic("agents: no descriptor for " + string(id))
	}
	return All[i]
}

// ProjectMarkers lists every agent's project-root markers.
func ProjectMarkers() []string {
	var out []string
	for _, d := range All {
		out = append(out, d.ProjectMarkers...)
	}
	return out
}

// MCPPath is the MCP config file for one scope, "" when unsupported.
func (d *Descriptor) MCPPath(root string, scope model.ResourceScope) string {
	switch {
	case scope == model.GlobalOnly && d.MCPGlobalPath != nil:
		return d.MCPGlobalPath()
	case scope == model.ProjectOnly && root != "" && d.MCPProjectPath != nil:
		return d.MCPProjectPath(root)
	}
	return ""
}

// SubAgentDir is the sub-agent directory for one scope, "" when unsupported.
func (d *Descriptor) SubAgentDir(root string, scope model.ResourceScope) string {
	switch {
	case d.SubAgents == nil:
		return ""
	case scope == model.GlobalOnly:
		return d.SubAgents.GlobalDir()
	case scope == model.ProjectOnly && root != "":
		return d.SubAgents.ProjectDir(root)
	}
	return ""
}

// SkillWritePath is the agent's Referrer directory for one scope, "" when the
// agent cannot hold skills there.
func (d *Descriptor) SkillWritePath(root string, scope model.ResourceScope) string {
	switch {
	case scope == model.GlobalOnly && d.GlobalSkills != nil:
		return d.GlobalSkills.Write()
	case scope == model.ProjectOnly && root != "" && d.ProjectSkills != nil:
		return d.ProjectSkills.Write(root)
	}
	return ""
}

// SkillReadPaths lists the dirs the agent reads, project first; within a scope
// the write slot comes first (first dir wins).
func (d *Descriptor) SkillReadPaths(root string, scope model.ResourceScope) []string {
	var out []string
	add := func(dirs ...string) {
		for _, dir := range dirs {
			if dir != "" {
				out = append(out, dir)
			}
		}
	}
	if scope != model.GlobalOnly && root != "" && d.ProjectSkills != nil {
		add(d.ProjectSkills.Write(root))
		if d.ProjectSkills.AlsoReads != nil {
			add(d.ProjectSkills.AlsoReads(root)...)
		}
		if d.SkillsUniversal {
			add(paths.Join(root, ".agents/skills"))
		}
	}
	if scope != model.ProjectOnly && d.GlobalSkills != nil {
		add(d.GlobalSkills.Write())
		if d.GlobalSkills.AlsoReads != nil {
			add(d.GlobalSkills.AlsoReads()...)
		}
		if d.SkillsUniversal {
			add(universalSkillsPath())
		}
	}
	return out
}

func universalSkillsPath() string {
	// Set-but-empty counts, unlike every other override.
	if config, ok := os.LookupEnv("XDG_CONFIG_HOME"); ok {
		return paths.Join(config, "agents/skills")
	}
	return under(under(paths.Home(), ".config"), "agents/skills") // two joins, as printed on Windows
}

// SharedWith lists the OTHER agents whose write slot is dir at this scope:
// granting or revoking there affects all of them.
func SharedWith(id model.AgentType, dir, root string, scope model.ResourceScope) []model.AgentType {
	out := []model.AgentType{}
	want := paths.ResolveExisting(dir)
	for _, other := range All {
		if other.ID == id {
			continue
		}
		if path := other.SkillWritePath(root, scope); path != "" && paths.ResolveExisting(path) == want {
			out = append(out, other.ID)
		}
	}
	return out
}
