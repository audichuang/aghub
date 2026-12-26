package skills

import (
	"errors"
	"slices"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// Mutation is what a skill write needs from its caller.
type Mutation struct {
	Scope model.WriteScope
	// Load reads the skills agent discovers in Scope, failing as a config load
	// does. A parameter because the loader is built on this package.
	Load func(agent model.AgentType) ([]model.Skill, error)
	// Probe logs an agent's availability, which Rust does while it plans a link.
	Probe func(agent model.AgentType)
	Log   output.Log

	// What the user said yes to: replacing skills they edited, and content with
	// warning signs.
	OverwriteEdits, AcceptFindings bool
	// Judged, when set, is the content that yes is about, per skill, as the
	// refusals gave it.
	Judged map[string]string
}

func lockScope(scope model.WriteScope) lock.Scope {
	if scope.ProjectRoot == "" {
		return lock.Global
	}
	return lock.Project(scope.ProjectRoot)
}

// Recover puts back, or clears away, what a killed run left in scope. A write
// calls it before its first read when that comes before the lock.
func Recover(scope model.WriteScope) { lock.Recover(lockScope(scope)) }

// guard takes the interprocess mutation lock of the scope, to be held from the
// first read that decides the write until any rollback is done.
func (m Mutation) guard(op string) (*lock.Guard, error) {
	held, err := lock.Acquire(op, lockScope(m.Scope))
	if err != nil {
		return nil, ioFailure(err)
	}
	return held, nil
}

// ioFailure is ConfigError::Io. Lock errors carry their own words, and a busy
// mutation lock is the one retryable failure.
func ioFailure(err error) error {
	var own *lock.Error
	if !errors.As(err, &own) {
		return model.IOError(err)
	}
	return lock.Coded(own)
}

// storeRoots are the places skill content lives whatever the agents configure.
func storeRoots(root string) []string {
	var out []string
	if config := paths.ConfigDir(); config != "" {
		out = append(out, paths.Join(config, "agents/skills"))
	}
	if home := paths.Home(); home != "" {
		for _, dir := range []string{".config/agents/skills", ".agents/skills", ".aghub"} {
			out = append(out, paths.Join(home, dir))
		}
	}
	if root != "" {
		out = append(out, paths.Join(root, ".agents/skills"))
		if store := paths.Join(root, ".aghub"); !isLink(store) {
			out = append(out, store)
		}
	}
	return out
}

// allowedRoots are the directories a skill removal may delete inside, resolved.
func allowedRoots(dirs []string, root string) []string {
	var out []string
	for _, dir := range append(storeRoots(root), dirs...) {
		if real, err := paths.Canonicalize(dir); err == nil && !slices.Contains(out, real) {
			out = append(out, real)
		}
	}
	return out
}

// contained reports whether what target resolves to lies in one of roots.
func contained(target string, roots []string) bool {
	real, err := paths.Canonicalize(target)
	return err == nil && slices.ContainsFunc(roots, func(root string) bool { return paths.Within(real, root) })
}
