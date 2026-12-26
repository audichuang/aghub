package update

import (
	"slices"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/settings"
	"github.com/audichuang/aghub/go/internal/skills"
)

type installed struct{ name, root string }

// managedSkills lists the skills the managed agents see at one scope (never
// Both), in agent order, then by name. Unlike load.Managed it drops each agent's
// resources before it reads the next: most agents read the same folders, and
// every one of them would hold a copy of every manifest.
func (d Deps) managedSkills(scope model.ResourceScope, root string) []installed {
	disabled, _, err := settings.ReadDisabled()
	if err != nil {
		d.Log.Warnf("ignoring unreadable agent settings in %s: %v", jsonc.Quote(paths.Native(paths.AppDataDir())), err)
	}
	d.Log.Debugf("loading resources for all agents in scope %s", load.ScopeName(scope))
	var out []installed
	for _, a := range agents.All {
		// An agent whose MCP, skill or sub-agent config cannot be read counts
		// for none of its skills.
		r, err := load.Load(a, root, scope, d.Log)
		if err != nil {
			d.Log.Warnf("failed to load resources for agent '%s': %v", a.ID, err)
			continue
		}
		if slices.Contains(disabled, a.ID) {
			continue
		}
		for _, s := range r.Skills {
			if folder := skills.Root(s); folder != "" {
				out = append(out, installed{s.Name, folder})
			}
		}
	}
	return out
}
