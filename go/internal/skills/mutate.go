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
}

// guard takes the interprocess mutation lock of the scope, to be held from the
// first read that decides the write until any rollback is done.
func (m Mutation) guard(op string) (*lock.Guard, error) {
	scope := lock.Global
	if m.Scope.ProjectRoot != "" {
		scope = lock.Project(m.Scope.ProjectRoot)
	}
	held, err := lock.Acquire(op, scope)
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
	code := model.CodeIO
	if own.Kind == lock.KindWouldBlock {
		code = model.CodeMutationLockBusy
	}
	return &model.Error{Code: code, Message: "IO error: " + own.Msg}
}

// allowedRoots are the directories a skill removal may delete inside, resolved.
func allowedRoots(dirs []string, root string) []string {
	var candidates []string
	if config := paths.ConfigDir(); config != "" {
		candidates = append(candidates, paths.Join(config, "agents/skills"))
	}
	if home := paths.Home(); home != "" {
		for _, dir := range []string{".config/agents/skills", ".agents/skills", ".aghub"} {
			candidates = append(candidates, paths.Join(home, dir))
		}
	}
	if root != "" {
		candidates = append(candidates, paths.Join(root, ".agents/skills"))
		if store := paths.Join(root, ".aghub"); !isLink(store) {
			candidates = append(candidates, store)
		}
	}
	var out []string
	for _, dir := range append(candidates, dirs...) {
		if real, err := canonical(dir); err == nil && !slices.Contains(out, real) {
			out = append(out, real)
		}
	}
	return out
}

// contained reports whether what target resolves to lies in one of roots.
func contained(target string, roots []string) bool {
	real, err := canonical(target)
	return err == nil && slices.ContainsFunc(roots, func(root string) bool { return within(real, root) })
}
