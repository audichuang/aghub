package api

import (
	"errors"
	"net/http"
	"os/exec"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/settings"
)

func init() {
	handle("GET /agents", listAgents)
	handle("GET /agents/availability", availability)
	handle("GET /agents/disabled", disabledAgents)
	handle("PUT /agents/disabled", setDisabledAgents)
	handle("GET /skills/coverage", coverage)
}

type scopeSupport struct {
	Global  bool `json:"global"`
	Project bool `json:"project"`
}

type skillCapabilities struct {
	Scopes         scopeSupport `json:"scopes"`
	Universal      bool         `json:"universal"`
	MutableGlobal  bool         `json:"mutable_global"`
	MutableProject bool         `json:"mutable_project"`
}

type mcpCapabilities struct {
	Scopes        scopeSupport `json:"scopes"`
	Stdio         bool         `json:"stdio"`
	Remote        bool         `json:"remote"`
	EnableDisable bool         `json:"enable_disable"`
}

type capabilities struct {
	Skills    skillCapabilities `json:"skills"`
	MCP       mcpCapabilities   `json:"mcp"`
	SubAgents struct {
		Scopes scopeSupport `json:"scopes"`
	} `json:"sub_agents"`
}

type skillsPaths struct {
	GlobalRead   []string `json:"global_read"`
	GlobalWrite  *string  `json:"global_write"`
	ProjectRead  []string `json:"project_read"`
	ProjectWrite *string  `json:"project_write"`
}

type agentInfo struct {
	ID           model.AgentType `json:"id"`
	DisplayName  string          `json:"display_name"`
	Capabilities capabilities    `json:"capabilities"`
	SkillsPaths  skillsPaths     `json:"skills_paths"`
}

// homeRelative writes the home prefix as "~".
func homeRelative(path string) string {
	if home := paths.Home(); home != "" {
		if rest, ok := strings.CutPrefix(path, home); ok {
			return "~" + rest
		}
	}
	return path
}

func shown(dirs []string) []string {
	out := make([]string, len(dirs))
	for i, dir := range dirs {
		out[i] = homeRelative(dir)
	}
	return out
}

// projectReads lists the project skill directories relative to the root.
func projectReads(d *agents.Descriptor) []string {
	if d.ProjectSkills == nil {
		return nil
	}
	dirs := []string{d.ProjectSkills.Write("")}
	if d.ProjectSkills.AlsoReads != nil {
		dirs = append(dirs, d.ProjectSkills.AlsoReads("")...)
	}
	if d.SkillsUniversal {
		dirs = append(dirs, ".agents/skills") // as Rust joins it, on Windows too
	}
	return slices.Compact(slices.DeleteFunc(dirs, func(dir string) bool { return dir == "" }))
}

func listAgents(*request) (any, error) {
	var out []agentInfo
	for _, d := range agents.All {
		info := agentInfo{ID: d.ID, DisplayName: d.DisplayName}
		c := &info.Capabilities
		c.Skills = skillCapabilities{
			Scopes:    scopeSupport{d.GlobalSkills != nil, d.ProjectSkills != nil},
			Universal: d.SkillsUniversal,
		}
		c.MCP = mcpCapabilities{
			Scopes: scopeSupport{d.MCPGlobalPath != nil, d.MCPProjectPath != nil},
			Stdio:  d.MCPStdio, Remote: d.MCPRemote, EnableDisable: d.MCPEnableDisable,
		}
		c.SubAgents.Scopes = scopeSupport{d.SubAgents != nil, d.SubAgents != nil}
		info.SkillsPaths = skillsPaths{
			GlobalRead:  shown(d.SkillReadPaths("", model.GlobalOnly)),
			ProjectRead: shown(projectReads(d)),
		}
		if d.GlobalSkills != nil {
			if dir := d.GlobalSkills.Write(); dir != "" {
				dir = homeRelative(dir)
				info.SkillsPaths.GlobalWrite, c.Skills.MutableGlobal = &dir, true
			}
		}
		if d.ProjectSkills != nil {
			if dir := d.ProjectSkills.Write(""); dir != "" {
				dir = homeRelative(dir)
				info.SkillsPaths.ProjectWrite, c.Skills.MutableProject = &dir, true
			}
		}
		out = append(out, info)
	}
	return out, nil
}

func availability(*request) (any, error) {
	type row struct {
		ID                 model.AgentType `json:"id"`
		HasGlobalDirectory bool            `json:"has_global_directory"`
		HasCLI             bool            `json:"has_cli"`
		IsAvailable        bool            `json:"is_available"`
	}
	var out []row
	for _, d := range agents.All {
		directory := false
		if d.DataDir != nil {
			if dir := d.DataDir(); dir != "" {
				directory = paths.Exists(dir)
			}
		}
		// A relative PATH entry counts, as it does for the Rust `which` crate.
		_, err := exec.LookPath(d.CLIName)
		cli := err == nil || errors.Is(err, exec.ErrDot)
		out = append(out, row{d.ID, directory, cli, directory || cli})
	}
	return out, nil
}

// disabledAgents is the selection every surface and every fan-out reads.
func disabledAgents(*request) (any, error) {
	disabled, configured, err := settings.ReadDisabled()
	if err != nil {
		return nil, internal("agent settings: " + err.Error())
	}
	ids := make([]string, len(disabled))
	for i, id := range disabled {
		ids[i] = string(id)
	}
	slices.Sort(ids)
	return struct {
		Agents     []string `json:"agents"`
		Configured bool     `json:"configured"`
	}{ids, configured}, nil
}

func setDisabledAgents(r *request) (any, error) {
	body, err := r.decode(object("SetDisabledAgentsRequest",
		field("agents", &jsonc.Type{Kind: jsonc.List, Elem: jsonString})))
	if err != nil {
		return nil, err
	}
	ids := strList(body, "agents")
	// Not silently dropped: the caller would believe an agent is off that
	// aghub still manages.
	for _, id := range ids {
		if _, err := model.ParseAgent(id); err != nil {
			return nil, fail(http.StatusBadRequest, "BAD_REQUEST", "unknown agent '"+id+"'")
		}
	}
	if err := settings.SetDisabled(ids); errors.As(err, new(*model.Error)) {
		return nil, err // the mutation lock is busy
	} else if err != nil {
		return nil, internal("agent settings: " + err.Error())
	}
	return disabledAgents(r)
}

func coverage(r *request) (any, error) {
	s, err := r.scope()
	if err != nil {
		return nil, err
	}
	if s.all {
		return nil, invalidParam("scope 'all' is not supported for coverage; use 'global' or 'project'")
	}
	label := "global"
	if s.root != "" {
		label = "project"
	}
	type row struct {
		ID         model.AgentType   `json:"id"`
		Scope      string            `json:"scope"`
		NeedsLink  bool              `json:"needs_link"`
		Supported  bool              `json:"supported"`
		SharedWith []model.AgentType `json:"shared_with"`
	}
	var out []row
	for _, d := range agents.All {
		dir := d.SkillWritePath(s.root, s.kind())
		shared := []model.AgentType{}
		if dir != "" {
			shared = agents.SharedWith(d.ID, dir, s.root, s.kind())
		}
		out = append(out, row{d.ID, label, dir != "", dir != "", shared})
	}
	return out, nil
}
