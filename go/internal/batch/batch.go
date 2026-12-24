// Package batch is the ONE policy for applying a mutation to several targets:
// every predictable failure is collected before anything is written, then every
// target is attempted and attributed. Surfaces only render the result.
package batch

import (
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/format"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// Failure is one target refused before any write.
type Failure[T any] struct {
	Target T
	Reason error
}

// Result is one attempted target.
type Result[T, O any] struct {
	Target T
	Output O
	Err    error
}

// Preflight collects the refusal of every target, in input order.
func Preflight[T any](targets []T, check func(T) error) []Failure[T] {
	var out []Failure[T]
	for _, t := range targets {
		if err := check(t); err != nil {
			out = append(out, Failure[T]{t, err})
		}
	}
	return out
}

func attempt[T, O any](targets []T, mutate func(T) (O, error)) []Result[T, O] {
	out := make([]Result[T, O], len(targets))
	for i, t := range targets {
		o, err := mutate(t)
		out[i] = Result[T, O]{t, o, err}
	}
	return out
}

// Run mutates every target, without failing fast, once all of them pass check.
func Run[T, O any](targets []T, check func(T) error, mutate func(T) (O, error)) ([]Result[T, O], []Failure[T]) {
	if failures := Preflight(targets, check); len(failures) > 0 {
		return nil, failures
	}
	return attempt(targets, mutate), nil
}

// RunShared is Run with one setup step shared by all targets; its failure is
// every target's failure.
func RunShared[T, S, O any](targets []T, check func(T) error, setup func([]T) (S, error),
	attribute func(T, S) (O, error)) ([]Result[T, O], []Failure[T]) {
	if failures := Preflight(targets, check); len(failures) > 0 {
		return nil, failures
	}
	prepared, err := setup(targets)
	return attempt(targets, func(t T) (O, error) {
		if err != nil {
			var none O
			return none, err
		}
		return attribute(t, prepared)
	}), nil
}

// RunStaged checks all targets, then attempts primary (copies) before secondary
// (deletes). One failed primary skips every secondary, so a failed copy can
// never leave the resource nowhere.
func RunStaged[T, O any](primary, secondary []T, check func(T) error, mutate func(T) (O, error),
	skipped func(T) error) ([]Result[T, O], []Failure[T]) {
	if failures := Preflight(slices.Concat(primary, secondary), check); len(failures) > 0 {
		return nil, failures
	}
	out := attempt(primary, mutate)
	failed := slices.ContainsFunc(out, func(r Result[T, O]) bool { return r.Err != nil })
	return append(out, attempt(secondary, func(t T) (O, error) {
		if failed {
			var none O
			return none, skipped(t)
		}
		return mutate(t)
	})...), nil
}

// ── multi-agent commands ────────────────────────────────────────────────────

// AgentRow is one agent's outcome.
type AgentRow struct {
	Agent   string          `json:"agent"`
	OK      bool            `json:"ok"`
	Outcome *string         `json:"outcome,omitempty"`
	Code    *string         `json:"code,omitempty"`
	Output  json.RawMessage `json:"output,omitempty"`
	Error   *string         `json:"error,omitempty"`
}

// AgentView is the envelope of a multi-agent command, rows in the order the
// agents were named.
type AgentView struct {
	SuccessCount int        `json:"success_count"`
	FailedCount  int        `json:"failed_count"`
	Results      []AgentRow `json:"results"`
}

// Mutation is one agent's mutation; its output must marshal to JSON.
type Mutation func(model.AgentType) (any, error)

func unsupportedAgents(operation string, failures []Failure[model.AgentType]) error {
	list := make([]string, len(failures))
	for i, f := range failures {
		list[i] = string(f.Target) + " (" + f.Reason.Error() + ")"
	}
	return model.Unsupported("agent(s) " + strings.Join(list, ", ") + " do not support this " + operation +
		" operation; nothing was written")
}

func runAgents(ids []model.AgentType, operation string, check func(model.AgentType) error, mutate Mutation) (AgentView, error) {
	results, failures := Run(ids, check, func(id model.AgentType) (json.RawMessage, error) {
		out, err := mutate(id)
		if err != nil {
			return nil, err
		}
		return output.Marshal(out)
	})
	if failures != nil {
		return AgentView{}, unsupportedAgents(operation, failures)
	}
	view := AgentView{Results: []AgentRow{}}
	for _, r := range results {
		row := AgentRow{Agent: string(r.Target), OK: r.Err == nil, Output: r.Output}
		if r.Err != nil {
			message := r.Err.Error()
			row.Error = &message
			view.FailedCount++
		} else {
			view.SuccessCount++
		}
		view.Results = append(view.Results, row)
	}
	return view, nil
}

func scopeWord(scope model.ResourceScope) string {
	switch scope {
	case model.ProjectOnly:
		return "project"
	case model.Both:
		return "global+project"
	}
	return "global"
}

// SupportsMCP reports whether the agent has an MCP config in the scope.
func SupportsMCP(d *agents.Descriptor, scope model.ResourceScope) bool {
	switch scope {
	case model.GlobalOnly:
		return d.MCPGlobalPath != nil
	case model.ProjectOnly:
		return d.MCPProjectPath != nil
	}
	return d.MCPGlobalPath != nil || d.MCPProjectPath != nil
}

// RunMCP applies one MCP mutation across agents. transport is what an add or
// update is about to write, nil when unknown.
func RunMCP(ids []model.AgentType, scope model.ResourceScope, toggle bool, transport *model.McpTransport,
	mutate Mutation) (AgentView, error) {
	return runAgents(ids, "MCP", func(id model.AgentType) error {
		d := agents.Get(id)
		if !SupportsMCP(d, scope) {
			return errors.New("no " + scopeWord(scope) + " MCP config")
		}
		if toggle && !d.MCPEnableDisable {
			return errors.New("no MCP enable/disable")
		}
		// A dialect without the transport refuses the write; catch it for every
		// target, or the batch writes some agents and then fails.
		if transport != nil {
			probe := model.McpServer{Name: "aghub-transport-probe", Enabled: true, Transport: *transport}
			if format.FitOf(d, probe) == format.Unsupported {
				name := map[model.TransportType]string{
					model.Stdio: "stdio", model.SSE: "SSE", model.StreamableHTTP: "streamable HTTP"}[transport.Type]
				return errors.New("no " + name + " MCP transport")
			}
		}
		return nil
	}, mutate)
}

// RunMCPCreate creates one server across agents. Agents reading one physical
// config share the write: a later "already exists" is that row's success when
// an earlier row of this batch wrote exactly what it reads.
func RunMCPCreate(ids []model.AgentType, ws model.WriteScope, name string, transport model.McpTransport,
	mutate Mutation) (AgentView, error) {
	scope := model.GlobalOnly
	if ws.ProjectRoot != "" {
		scope = model.ProjectOnly
	}
	type written struct {
		server model.McpServer
		output any
	}
	credits := map[string]written{}
	return RunMCP(ids, scope, false, &transport, func(id model.AgentType) (any, error) {
		out, err := mutate(id)
		var coded *model.Error
		exists := errors.As(err, &coded) && coded.Code == model.CodeResourceExists
		if err != nil && !exists {
			return nil, err
		}
		d := agents.Get(id)
		path := d.MCPPath(ws.ProjectRoot, scope)
		if path == "" || d.MCP == nil {
			return out, err
		}
		// Resolving creates the parent dir, so only rows that reached disk get here.
		backing, backingErr := format.BackingPath(path)
		if backingErr != nil {
			return out, err
		}
		if _, ok := credits[backing]; err != nil && !ok {
			return nil, err
		}
		servers, loadErr := format.Load(d.MCP, path)
		i := slices.IndexFunc(servers, func(s model.McpServer) bool { return s.Name == name })
		if loadErr != nil || i < 0 {
			return out, err
		}
		if err == nil {
			credits[backing] = written{servers[i], out}
			return out, nil
		}
		if format.Equal(servers[i], credits[backing].server) {
			return credits[backing].output, nil
		}
		return nil, err
	})
}

// SkillPreflight refuses agents that hold no skills in the scope.
func SkillPreflight(ids []model.AgentType, scope model.ResourceScope) error {
	failures := Preflight(ids, func(id model.AgentType) error {
		d := agents.Get(id)
		global, project := d.GlobalSkills != nil, d.ProjectSkills != nil
		if scope == model.GlobalOnly && global || scope == model.ProjectOnly && project || scope == model.Both && (global || project) {
			return nil
		}
		return errors.New("no " + scopeWord(scope) + " skill config")
	})
	if failures != nil {
		return unsupportedAgents("skill", failures)
	}
	return nil
}

// RunSkill applies one skill mutation across agents.
func RunSkill(ids []model.AgentType, scope model.ResourceScope, mutate Mutation) (AgentView, error) {
	if err := SkillPreflight(ids, scope); err != nil {
		return AgentView{}, err
	}
	return runAgents(ids, "skill", func(model.AgentType) error { return nil }, mutate)
}

// ── removal identity ────────────────────────────────────────────────────────

// Backing is a file's identity, not its path: symlinks are resolved and, on
// unix, hard links are one file.
type Backing struct {
	Path string
	info os.FileInfo // nil when the file does not exist, and on Windows
}

// BackingOf resolves path.
func BackingOf(path string) Backing {
	// Rust prints this path in its refusals, \\?\ prefix and all.
	b := Backing{Path: lock.Verbatim(lock.ResolveExisting(path))}
	if info, err := os.Stat(b.Path); err == nil && runtime.GOOS != "windows" {
		b.info = info
	}
	return b
}

// Is reports whether both name one file.
func (b Backing) Is(other Backing) bool {
	switch {
	case b.info != nil && other.info != nil:
		return os.SameFile(b.info, other.info)
	case b.info == nil && other.info == nil:
		return b.Path == other.Path
	}
	return false
}

// Credits tracks which removal rows of one command really emptied their
// backing, so a later row sharing it reads "already gone" as success. Sharing
// alone is not the credential.
type Credits[K comparable] struct {
	resolved map[K]Backing
	credited []K
}

// NewCredits resolves each removal target's backing up front.
func NewCredits[K comparable](keys []K, backing func(K) (Backing, bool)) *Credits[K] {
	c := &Credits[K]{resolved: map[K]Backing{}}
	for _, k := range keys {
		if b, ok := backing(k); ok {
			c.resolved[k] = b
		}
	}
	return c
}

// Credit records that this row really removed something.
func (c *Credits[K]) Credit(key K) { c.credited = append(c.credited, key) }

// AlreadyTaken reports whether an earlier row emptied the backing key reads.
func (c *Credits[K]) AlreadyTaken(key K) bool {
	mine, ok := c.resolved[key]
	return ok && slices.ContainsFunc(c.credited, func(k K) bool {
		took, ok := c.resolved[k]
		return ok && took.Is(mine)
	})
}
