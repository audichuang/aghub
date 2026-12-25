package skills

import (
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

// PluginRoot is where one installed Claude Code plugin lives.
type PluginRoot struct {
	Plugin, Path string
}

// PluginRoots lists the installed plugins. Reading them may run `claude`, so a
// mutation asks before it takes the mutation lock; an empty answer (none, or
// unreadable) refuses nothing.
type PluginRoots func() []PluginRoot

// RefuseOwned refuses to action a skill that a plugin owns. The leaf of path is
// not resolved: unlinking a Referrer into a plugin deletes no plugin file.
func RefuseOwned(roots []PluginRoot, path, skill, action string) error {
	identity := entryIdentity(path)
	for _, root := range roots {
		if paths.Within(path, root.Path) || paths.Within(identity, paths.ResolveExisting(root.Path)) {
			return model.ManagedResource("Cannot " + action + " skill '" + skill + "' managed by plugin '" + root.Plugin + "'")
		}
	}
	return nil
}
