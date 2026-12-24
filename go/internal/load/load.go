// Package load reads what agents hold from their config files.
package load

import (
	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/format"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/settings"
	"github.com/audichuang/aghub/go/internal/skills"
	"github.com/audichuang/aghub/go/internal/subagent"

	"errors"
	"io/fs"
	"os"
	"slices"
	"unicode/utf8"
)

// Resources is what one agent holds.
type Resources struct {
	Skills    []model.Skill
	Mcps      []model.McpServer
	SubAgents []model.SubAgent
}

// AgentResources is one row of a cross-agent listing.
type AgentResources struct {
	Agent model.AgentType
	Resources
}

// ScopeName is the scope as the -v lines spell it.
func ScopeName(scope model.ResourceScope) string {
	switch scope {
	case model.ProjectOnly:
		return "ProjectOnly"
	case model.Both:
		return "Both"
	}
	return "GlobalOnly"
}

// Load reads one agent's resources. Under Both, project and global are merged
// and either one failing fails the load.
func Load(d *agents.Descriptor, root string, scope model.ResourceScope, log output.Log) (Resources, error) {
	log.Debugf("loading config for agent '%s' with scope %s", d.ID, ScopeName(scope))
	if scope == model.Both {
		log.Debugf("loading merged config for agent '%s' across scopes", d.ID)
		r, err := merge(d, root, log, false)
		if err == nil {
			log.Debugf("merged config for agent '%s' with %d skills, %d mcps, %d sub-agents",
				d.ID, len(r.Skills), len(r.Mcps), len(r.SubAgents))
		}
		return r, err
	}
	r, err := config(d, root, scope)
	if err == nil {
		log.Debugf("loaded config for agent '%s' with %d skills, %d mcps, %d sub-agents",
			d.ID, len(r.Skills), len(r.Mcps), len(r.SubAgents))
	}
	return r, err
}

// All reads every registered agent, in registry order. An agent that cannot be
// read is warned about and listed empty. Under Both each resource carries its
// source and the scopes fail independently.
func All(scope model.ResourceScope, root string, log output.Log) []AgentResources {
	log.Debugf("loading resources for all agents in scope %s", ScopeName(scope))
	var out []AgentResources
	for _, d := range agents.All {
		var r Resources
		if scope == model.Both {
			log.Debugf("loading both-scope annotated config for agent '%s'", d.ID)
			r, _ = merge(d, root, log, true)
			log.Debugf("loaded annotated resources for agent '%s': %d skills, %d mcps, %d sub-agents",
				d.ID, len(r.Skills), len(r.Mcps), len(r.SubAgents))
		} else {
			loaded, err := Load(d, root, scope, log)
			if err != nil {
				log.Warnf("failed to load resources for agent '%s': %v", d.ID, err)
			} else {
				r = loaded
				source := model.SourceGlobal
				if scope == model.ProjectOnly {
					source = model.SourceProject
				}
				annotate(r, source)
			}
		}
		out = append(out, AgentResources{d.ID, r})
	}
	return out
}

// Managed is All without the agents the user turned off: the set a fan-out that
// writes may touch. "Who else holds this?" must keep asking All. An unreadable
// selection manages every agent.
func Managed(scope model.ResourceScope, root string, log output.Log) []AgentResources {
	disabled, _, err := settings.ReadDisabled()
	if err != nil {
		log.Warnf("ignoring unreadable agent settings in %q: %v", paths.AppDataDir(), err)
	}
	return slices.DeleteFunc(All(scope, root, log), func(a AgentResources) bool {
		return slices.Contains(disabled, a.Agent)
	})
}

func annotate(r Resources, source model.ConfigSource) {
	for i := range r.Skills {
		r.Skills[i].Source = &source
	}
	for i := range r.Mcps {
		r.Mcps[i].Source = &source
	}
	for i := range r.SubAgents {
		r.SubAgents[i].Source = &source
	}
}

// merge joins the project and global layers, project first. Skills and
// sub-agents are one per name; MCP servers are all kept. annotated tags each
// with its source, skips a failing layer, and lets only global entries be
// shadowed.
func merge(d *agents.Descriptor, root string, log output.Log, annotated bool) (Resources, error) {
	var out Resources
	seenSkills, subAgents := map[string]bool{}, map[string]bool{}
	for _, layer := range []struct {
		scope  model.ResourceScope
		source model.ConfigSource
		name   string
	}{{model.ProjectOnly, model.SourceProject, "project"}, {model.GlobalOnly, model.SourceGlobal, "global"}} {
		project := layer.scope == model.ProjectOnly
		mcp, skill, sub := supports(d, layer.scope)
		if project && root == "" || !mcp && !skill && !sub {
			continue
		}
		layerRoot := ""
		if project {
			layerRoot = root
		}
		r, err := config(d, layerRoot, layer.scope)
		if err != nil {
			if !annotated {
				return Resources{}, err
			}
			log.Debugf("%s scope failed to load for agent '%s': %v", layer.name, d.ID, err)
			continue
		}
		if annotated {
			annotate(r, layer.source)
		}
		// Annotated project entries are never dropped, even repeated names.
		shadowable := !annotated || !project
		for _, s := range r.Skills {
			if shadowable && seenSkills[s.Name] {
				continue
			}
			if !annotated || project {
				seenSkills[s.Name] = true
			}
			out.Skills = append(out.Skills, s)
		}
		out.Mcps = append(out.Mcps, r.Mcps...)
		for _, a := range r.SubAgents {
			if shadowable && subAgents[a.Name] {
				continue
			}
			if !annotated || project {
				subAgents[a.Name] = true
			}
			out.SubAgents = append(out.SubAgents, a)
		}
	}
	return out, nil
}

// supports says which resources the agent has a place for in one scope.
func supports(d *agents.Descriptor, scope model.ResourceScope) (mcp, skill, sub bool) {
	if scope == model.ProjectOnly {
		return d.MCPProjectPath != nil, d.ProjectSkills != nil, d.SubAgents != nil
	}
	return d.MCPGlobalPath != nil, d.GlobalSkills != nil, d.SubAgents != nil
}

// config reads one layer: MCP servers, then skills, then sub-agents. The first
// failure wins.
func config(d *agents.Descriptor, root string, scope model.ResourceScope) (r Resources, err error) {
	mcp, skill, sub := supports(d, scope)
	if path := d.MCPPath(root, scope); mcp && path != "" && d.MCP != nil {
		content, err := os.ReadFile(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return r, model.IOError(err)
		case !utf8.Valid(content):
			return r, model.IOError(errors.New("stream did not contain valid UTF-8"))
		default:
			if r.Mcps, err = format.Parse(d.MCP, string(content)); err != nil {
				return r, err
			}
		}
	}
	if skill {
		if r.Skills, err = skills.ReadDirs(d.SkillReadPaths(root, scope)); err != nil {
			return r, err
		}
	}
	if sub {
		r.SubAgents, err = subagent.Load(d, root, scope)
	}
	return r, err
}
