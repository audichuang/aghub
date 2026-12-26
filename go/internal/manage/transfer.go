package manage

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/batch"
	"github.com/audichuang/aghub/go/internal/format"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/subagent"
)

// Target is one agent in one scope; Root is "" for the global one.
type Target struct {
	Agent model.AgentType
	Root  string
}

// Label is "global" or "project".
func (t Target) Label() string {
	if t.Root == "" {
		return "global"
	}
	return "project"
}

// Locator is the resource a transfer or reconcile starts from.
type Locator struct {
	Target
	Name string
}

// The two things a plan can do to its target.
const (
	Copy   = "copy"
	Delete = "delete"
)

// Plan is one row of a transfer or reconcile.
type Plan struct {
	Target Target
	Action string
}

// OperationView is the wire shape of one row.
type OperationView struct {
	Agent       string `json:"agent"`
	Scope       string `json:"scope"`
	ProjectRoot string `json:"project_root,omitempty"`
	Action      string `json:"action"`
	Success     bool   `json:"success"`
	OK          bool   `json:"ok"` // the name the multi-agent envelope uses
	// AlreadyPresent: the target held it already, nothing was written.
	AlreadyPresent       bool     `json:"already_present"`
	Error                *string  `json:"error,omitempty"`
	Outcome              string   `json:"outcome,omitempty"`
	StillReadBy          []string `json:"still_read_by,omitzero"`
	StillReadByManaged   []string `json:"still_read_by_managed,omitzero"`
	StillReadByUnmanaged []string `json:"still_read_by_unmanaged,omitzero"`
}

// BatchView is the wire shape of a whole transfer or reconcile.
type BatchView struct {
	SuccessCount int             `json:"success_count"`
	FailedCount  int             `json:"failed_count"`
	Results      []OperationView `json:"results"`
}

// Row is the view of one attempted plan.
func Row(plan Plan, alreadyPresent bool, err error) OperationView {
	v := OperationView{
		Agent: string(plan.Target.Agent), Scope: plan.Target.Label(), ProjectRoot: plan.Target.Root,
		Action: plan.Action, Success: err == nil, OK: err == nil, AlreadyPresent: err == nil && alreadyPresent,
	}
	if err != nil {
		message := err.Error()
		v.Error = &message
	}
	return v
}

// NewBatchView counts the rows.
func NewBatchView(rows []OperationView) BatchView {
	v := BatchView{Results: append([]OperationView{}, rows...)}
	for _, row := range rows {
		if row.Success {
			v.SuccessCount++
		} else {
			v.FailedCount++
		}
	}
	return v
}

func batchView(results []batch.Result[Plan, bool]) BatchView {
	rows := make([]OperationView, len(results))
	for i, r := range results {
		rows[i] = Row(r.Target, r.Output, r.Err)
	}
	return NewBatchView(rows)
}

// EnsureDisjoint refuses an agent in both sets: adds run first, so it would
// silently net to a delete.
func EnsureDisjoint(added, removed []model.AgentType) error {
	for _, a := range added {
		if slices.Contains(removed, a) {
			return model.InvalidConfig("agent '" + string(a) + "' appears in both add and remove")
		}
	}
	return nil
}

// EnsureReconcilable requires a removal to be confirmed.
func EnsureReconcilable(added, removed []model.AgentType, confirm bool) error {
	if err := EnsureDisjoint(added, removed); err != nil {
		return err
	}
	if len(removed) > 0 && !confirm {
		return model.InvalidConfig("reconcile would remove this resource from " + strconv.Itoa(len(removed)) +
			" agent(s); confirm the removal explicitly to proceed")
	}
	return nil
}

// EnsureDestinations refuses a transfer that would copy nothing.
func EnsureDestinations(destinations []Target) error {
	if len(destinations) == 0 {
		return model.InvalidConfig("no destination agents given; specify at least one target")
	}
	return nil
}

// UniqueTargets drops repeated targets, keeping the order.
func UniqueTargets(targets []Target) []Target {
	var out []Target
	for _, t := range targets {
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// CopyPlans is one copy per destination.
func CopyPlans(destinations []Target) []Plan {
	out := make([]Plan, len(destinations))
	for i, t := range destinations {
		out[i] = Plan{t, Copy}
	}
	return out
}

// ReconcilePlans is the copy rows and the delete rows. Deletes are deduplicated
// so a repeat cannot spend the credit its twin earned.
func ReconcilePlans(added, removed []model.AgentType, root string) (copies, deletes []Plan, removing []Target) {
	for _, a := range added {
		copies = append(copies, Plan{Target{a, root}, Copy})
	}
	for _, a := range removed {
		if t := (Target{a, root}); !slices.Contains(removing, t) {
			removing = append(removing, t)
			deletes = append(deletes, Plan{t, Delete})
		}
	}
	return copies, deletes, removing
}

// PreflightError reports every refused row; it stays "unsupported" when all of
// them are.
func PreflightError(operation string, failures []batch.Failure[Plan]) error {
	unsupported := len(failures) > 0
	rows := make([]string, len(failures))
	var rejected []model.RejectedTarget // only the API answers with these
	for i, f := range failures {
		var coded *model.Error
		is := errors.As(f.Reason, &coded)
		unsupported = unsupported && is && coded.Code == model.CodeUnsupportedOperation
		agent := string(f.Target.Target.Agent)
		rows[i] = f.Target.Action + " " + agent + " (" + f.Target.Target.Label() + "): " + f.Reason.Error()
		if !is || len(coded.Rejected) == 0 {
			rejected = append(rejected, model.RejectedTarget{Agent: agent, Reason: f.Reason.Error()})
			continue
		}
		for _, t := range coded.Rejected {
			t.Agent = cmp.Or(t.Agent, agent)
			rejected = append(rejected, t)
		}
	}
	message := operation + " preflight failed; nothing was written: " + strings.Join(rows, "; ")
	err := model.InvalidConfig(message)
	if unsupported {
		err = model.Unsupported(message)
	}
	err.Rejected = rejected
	return err
}

// LogOutcome is the per-row commentary.
func LogOutcome(log output.Log, resource, name string, plan Plan, err error) {
	if err == nil {
		log.Debugf("%s %s '%s' for agent '%s' in %s scope succeeded",
			plan.Action, resource, name, plan.Target.Agent, plan.Target.Label())
		return
	}
	log.Warnf("%s %s '%s' for agent '%s' in %s scope failed: %s",
		plan.Action, resource, name, plan.Target.Agent, plan.Target.Label(), err)
}

// ── what a removal must not destroy ─────────────────────────────────────────

// Backed is what a backing lookup could determine about one target. "Holds no
// such resource" (Path "") differs from "cannot tell" (Unknown), which the
// guard treats as a collision.
type Backed struct {
	Path    string
	Unknown bool
}

// Protected is a target a removal must leave intact; Named is false for one the
// command never mentioned.
type Protected struct {
	Target Target
	Named  bool
}

// ProtectedTargets is the copies, the source unless it is being removed, and
// with roster every other agent in the registry that is not being removed.
func ProtectedTargets(copies []Plan, source Locator, sourceRemoved bool, removing []Target, roster bool) []Protected {
	var out []Protected
	for _, p := range copies {
		out = append(out, Protected{p.Target, true})
	}
	if !sourceRemoved {
		out = append(out, Protected{source.Target, true})
	}
	if roster {
		for _, d := range agents.All {
			is := func(t Target) bool { return t.Agent == d.ID }
			if !slices.ContainsFunc(removing, is) && !slices.ContainsFunc(out, func(p Protected) bool { return is(p.Target) }) {
				out = append(out, Protected{Target{d.ID, source.Root}, false})
			}
		}
	}
	return out
}

// EnsureRemovalsSpare refuses a removal that would take the resource from a
// protected target sharing the file. deleting words the remedy for a direct
// delete instead of a reconcile.
func EnsureRemovalsSpare(protect []Protected, removing []Target, source model.AgentType,
	backing func(Target) Backed, deleting bool) error {
	for _, del := range removing {
		// A delete target that cannot be read fails its own row.
		d := backing(del)
		if d.Path == "" {
			continue
		}
		mine := batch.BackingOf(d.Path)
		for _, kept := range protect {
			if kept.Target.Agent == del.Agent {
				continue
			}
			k := backing(kept.Target)
			gone, other := "'"+string(del.Agent)+"'", "'"+string(kept.Target.Agent)+"'"
			if k.Unknown {
				remedy := "name it in this reconcile too"
				if deleting {
					remedy = "include it in this delete too"
				}
				return model.InvalidConfig("cannot tell whether " + other + " shares the same file as " + gone +
					" — its configuration failed to load, so removing from " + gone + " might take it from " + other +
					" as well. Fix that agent's config, or " + remedy + ".")
			}
			if k.Path == "" || !mine.Is(batch.BackingOf(k.Path)) {
				continue
			}
			role, remedy := "", "Drop "+gone+" from this reconcile."
			switch {
			case deleting:
				remedy = "Delete it from both in one request (CLI: `-a " + string(del.Agent) + "," +
					string(kept.Target.Agent) + "`; desktop: select both agents), or leave it in place."
			case kept.Target.Agent == source:
				role = " (the --from-agent source of this reconcile)"
			case !kept.Named:
				role = " — an agent this reconcile never named —"
				remedy = "Add " + other + " to --remove as well (repeat the flag; it takes no comma list), or drop " +
					gone + " from this reconcile."
			}
			return model.InvalidConfig(gone + " and " + other + role + " resolve to the same place on disk (" +
				paths.Native(mine.Path) + "), so removing it from the first would take it from the second as well — " +
				"not a state that can exist. " + remedy)
		}
	}
	return nil
}

func mcpBacked(t Target) Backed {
	return Backed{Path: New(t.Agent, t.Root, output.Log{}).MCPPath()}
}

func ensureDeleteSpares(agent model.AgentType, root string, requested []model.AgentType) error {
	_, _, removing := ReconcilePlans(nil, requested, root)
	source := Locator{Target: Target{agent, root}}
	return EnsureRemovalsSpare(ProtectedTargets(nil, source, true, removing, true), removing, agent, mcpBacked, true)
}

// removalCredit reads a row that found nothing as success when a sibling row of
// the same command already emptied the shared file.
func removalCredit(err error, t Target, credits *batch.Credits[model.AgentType]) error {
	switch {
	case err == nil:
		credits.Credit(t.Agent)
	case IsNotFound(err) && credits.AlreadyTaken(t.Agent):
		return nil
	}
	return err
}

func newCredits(removing []Target, root string, backing func(Target) Backed) *batch.Credits[model.AgentType] {
	ids := make([]model.AgentType, len(removing))
	for i, t := range removing {
		ids[i] = t.Agent
	}
	return batch.NewCredits(ids, func(id model.AgentType) (batch.Backing, bool) {
		b := backing(Target{id, root})
		if b.Path == "" {
			return batch.Backing{}, false
		}
		return batch.BackingOf(b.Path), true
	})
}

func loaded(t Target, log output.Log) (*Manager, error) {
	m := New(t.Agent, t.Root, log)
	return m, m.Load()
}

// ── MCP ─────────────────────────────────────────────────────────────────────

func sourceMCP(source Locator, log output.Log) (model.McpServer, error) {
	m, err := loaded(source.Target, log)
	if err != nil {
		return model.McpServer{}, err
	}
	if s := m.MCP(source.Name); s != nil {
		return *s, nil
	}
	return model.McpServer{}, model.ResourceNotFound("MCP server", source.Name)
}

// mcpFits refuses a copy the target cannot take. lossless is for callers that
// delete the original afterwards.
func mcpFits(t Target, server model.McpServer, lossless bool) error {
	m := New(t.Agent, t.Root, output.Log{})
	if !batch.SupportsMCP(m.D, m.Scope()) {
		return m.unsupported("copy", "MCP server")
	}
	switch fit := format.FitOf(m.D, server); {
	case fit == format.Unsupported:
		return m.unsupported("copy incompatible", "MCP server")
	case fit == format.Lossy && lossless:
		return m.unsupported("copy without losing fields", "MCP server")
	}
	return nil
}

// copyMCP reports true when the target already held an equal server.
func copyMCP(t Target, server model.McpServer, log output.Log) (bool, error) {
	m, err := loaded(t, log)
	if err != nil {
		return false, err
	}
	if have := m.MCP(server.Name); have != nil {
		if format.Equal(*have, server) {
			return true, nil
		}
		return false, model.ResourceExists("MCP server", server.Name)
	}
	return false, m.AddMCP(server)
}

func mcpRepresentable(source Locator, server model.McpServer) error {
	m := New(source.Agent, source.Root, output.Log{})
	path := m.MCPPath()
	if path == "" {
		return model.InvalidConfig("MCP source path unavailable")
	}
	content, err := paths.ReadFile(path)
	if err != nil {
		return model.IOError(err)
	}
	if m.D.MCP == nil {
		return model.InvalidConfig("MCP source serializer unavailable")
	}
	extra, err := format.UnmanagedSourceFields(m.D.MCP, server, string(content))
	if err != nil {
		return err
	}
	if extra {
		return model.InvalidConfig("MCP server '" + source.Name +
			"' has unmanaged fields that cannot be copied before removing its source")
	}
	return nil
}

// TransferMCP copies the source server to every destination.
func TransferMCP(source Locator, destinations []Target, log output.Log) (BatchView, error) {
	server, err := sourceMCP(source, log)
	if err != nil {
		return BatchView{}, err
	}
	destinations = UniqueTargets(destinations)
	if err := EnsureDestinations(destinations); err != nil {
		return BatchView{}, err
	}
	log.Debugf("transferring MCP '%s' to %d destination(s)", server.Name, len(destinations))
	results, failures := batch.Run(CopyPlans(destinations),
		func(p Plan) error { return mcpFits(p.Target, server, false) },
		func(p Plan) (bool, error) {
			present, err := copyMCP(p.Target, server, log)
			LogOutcome(log, "MCP", server.Name, p, err)
			return present, err
		})
	if failures != nil {
		return BatchView{}, PreflightError("MCP transfer", failures)
	}
	return batchView(results), nil
}

// mcpPlan is everything decided before the first write, so that the preview and
// the commit answer alike.
type mcpPlan struct {
	server          model.McpServer
	sourceRemoved   bool
	copies, deletes []Plan
	removing        []Target
	protect         []Protected
}

func planMCP(source Locator, added, removed []model.AgentType, log output.Log) (p mcpPlan, err error) {
	if err := EnsureDisjoint(added, removed); err != nil {
		return p, err
	}
	if p.server, err = sourceMCP(source, log); err != nil {
		return p, err
	}
	p.sourceRemoved = slices.Contains(removed, source.Agent)
	p.copies, p.deletes, p.removing = ReconcilePlans(added, removed, source.Root)
	if p.sourceRemoved && len(p.copies) > 0 {
		if err := mcpRepresentable(source, p.server); err != nil {
			return p, err
		}
	}
	p.protect = ProtectedTargets(p.copies, source, p.sourceRemoved, p.removing, true)
	return p, EnsureRemovalsSpare(p.protect, p.removing, source.Agent, mcpBacked, false)
}

func (p mcpPlan) preflight(row Plan) error {
	if row.Action == Copy {
		return mcpFits(row.Target, p.server, p.sourceRemoved)
	}
	return nil
}

// ReconcileMCPPreview refuses what ReconcileMCP would, without writing.
func ReconcileMCPPreview(source Locator, added, removed []model.AgentType, log output.Log) error {
	p, err := planMCP(source, added, removed, log)
	if err != nil {
		return err
	}
	if failures := batch.Preflight(slices.Concat(p.copies, p.deletes), p.preflight); failures != nil {
		return PreflightError("MCP reconcile", failures)
	}
	return nil
}

// ReconcileMCP copies the server to the added agents, then removes it from the
// removed ones.
func ReconcileMCP(source Locator, added, removed []model.AgentType, confirm bool, log output.Log) (BatchView, error) {
	if err := EnsureReconcilable(added, removed, confirm); err != nil {
		return BatchView{}, err
	}
	p, err := planMCP(source, added, removed, log)
	if err != nil {
		return BatchView{}, err
	}
	log.Debugf("reconciling MCP '%s' with %d added and %d removed agent(s)", p.server.Name, len(added), len(removed))
	credits := newCredits(p.removing, source.Root, mcpBacked)
	results, failures := batch.RunStaged(p.copies, p.deletes, p.preflight,
		func(row Plan) (present bool, err error) {
			name := p.server.Name
			if row.Action == Copy {
				present, err = copyMCP(row.Target, p.server, log)
			} else {
				name = source.Name
				err = removalCredit(p.delete(source, row.Target, log), row.Target, credits)
			}
			LogOutcome(log, "MCP", name, row, err)
			return present, err
		},
		func(row Plan) error {
			return model.InvalidConfig("skipped delete of MCP '" + source.Name + "' for agent '" +
				string(row.Target.Agent) + "': a copy to another agent failed first; nothing was removed")
		})
	if failures != nil {
		return BatchView{}, PreflightError("MCP reconcile", failures)
	}
	return batchView(results), nil
}

// delete removes the server from one target, re-checking under its lock: a copy
// may have moved the file the target reads, and the source may have changed.
func (p mcpPlan) delete(source Locator, t Target, log output.Log) error {
	m, err := loaded(t, log)
	if err != nil {
		return err
	}
	_, err = m.RemoveMCP(source.Name, false, func(current []model.McpServer) error {
		if err := EnsureRemovalsSpare(p.protect, []Target{t}, source.Agent, mcpBacked, false); err != nil {
			return err
		}
		if !p.sourceRemoved || indexMCP(current, source.Name) < 0 {
			return nil
		}
		from, to := mcpBacked(source.Target), mcpBacked(t)
		if from.Path == "" || to.Path == "" {
			return model.InvalidConfig("cannot verify MCP source backing during reconcile")
		}
		if !batch.BackingOf(from.Path).Is(batch.BackingOf(to.Path)) {
			return nil
		}
		// A sibling row can delete the source first, so read it through the
		// source's own dialect.
		actual, err := sourceMCP(source, log)
		if err != nil {
			return err
		}
		if !format.Equal(actual, p.server) {
			return model.InvalidConfig("MCP server '" + source.Name + "' changed in its source during reconcile; retry")
		}
		if len(p.copies) == 0 {
			return nil
		}
		if err := mcpRepresentable(source, actual); err != nil {
			return err
		}
		for _, c := range p.copies {
			copied, err := loaded(c.Target, log)
			if err != nil {
				return err
			}
			if have := copied.MCP(source.Name); have == nil || !format.Equal(*have, p.server) {
				return model.InvalidConfig("MCP server '" + source.Name + "' changed in target '" +
					string(c.Target.Agent) + "' during reconcile; source kept")
			}
		}
		return nil
	})
	return err
}

// ── sub-agents ──────────────────────────────────────────────────────────────

func sourceSubAgent(source Locator, log output.Log) (model.SubAgent, error) {
	m, err := loaded(source.Target, log)
	if err != nil {
		return model.SubAgent{}, err
	}
	if a := m.SubAgent(source.Name); a != nil {
		return *a, nil
	}
	return model.SubAgent{}, model.ResourceNotFound("sub-agent", source.Name)
}

func subAgentFits(t Target, a model.SubAgent, lossless bool) error {
	m := New(t.Agent, t.Root, output.Log{})
	if !m.SupportsSubAgents() {
		return m.unsupported("copy", "sub-agent")
	}
	if _, err := subagent.Original(a); err != nil {
		return err
	}
	if lossless && t.Agent == model.Codex && a.ExtraFrontmatter != nil && len(a.ExtraFrontmatter.Content) > 0 {
		return m.unsupported("copy without losing fields", "sub-agent")
	}
	return nil
}

func copySubAgent(t Target, a model.SubAgent, log output.Log) (bool, error) {
	m, err := loaded(t, log)
	if err != nil {
		return false, err
	}
	if have := m.SubAgent(a.Name); have != nil {
		if sameContent(*have, a) {
			return true, nil
		}
		return false, model.ResourceExists("sub_agent", a.Name)
	}
	return false, m.AddSubAgent(a)
}

// TransferSubAgent copies the source definition to every destination.
func TransferSubAgent(source Locator, destinations []Target, log output.Log) (BatchView, error) {
	a, err := sourceSubAgent(source, log)
	if err != nil {
		return BatchView{}, err
	}
	destinations = UniqueTargets(destinations)
	if err := EnsureDestinations(destinations); err != nil {
		return BatchView{}, err
	}
	log.Debugf("transferring sub-agent '%s' to %d destination(s)", a.Name, len(destinations))
	results, failures := batch.Run(CopyPlans(destinations),
		func(p Plan) error { return subAgentFits(p.Target, a, false) },
		func(p Plan) (bool, error) {
			present, err := copySubAgent(p.Target, a, log)
			LogOutcome(log, "sub-agent", a.Name, p, err)
			return present, err
		})
	if failures != nil {
		return BatchView{}, PreflightError("sub-agent transfer", failures)
	}
	return batchView(results), nil
}

type subAgentPlan struct {
	agent           model.SubAgent
	sourceRemoved   bool
	copies, deletes []Plan
	removing        []Target
	protect         []Protected
	backed          func(Target) Backed
}

func planSubAgent(source Locator, added, removed []model.AgentType, log output.Log) (p subAgentPlan, err error) {
	if err := EnsureDisjoint(added, removed); err != nil {
		return p, err
	}
	if p.agent, err = sourceSubAgent(source, log); err != nil {
		return p, err
	}
	p.sourceRemoved = slices.Contains(removed, source.Agent)
	p.copies, p.deletes, p.removing = ReconcilePlans(added, removed, source.Root)
	if p.sourceRemoved && len(p.copies) > 0 && source.Agent == model.Codex {
		if p.agent.SourcePath == nil {
			return p, model.InvalidConfig("Codex sub-agent source path unavailable")
		}
		extra, err := subagent.HasUnmanagedFields(*p.agent.SourcePath)
		if err != nil {
			return p, err
		}
		if extra {
			return p, model.InvalidConfig("Codex sub-agent '" + source.Name +
				"' has unmanaged fields that cannot be copied before removing its source")
		}
	}
	// Each sub-agent is its own file, so the key is the path this target sees.
	p.backed = func(t Target) Backed {
		m, err := loaded(t, log)
		if err != nil {
			return Backed{Unknown: true}
		}
		if a := m.SubAgent(source.Name); a != nil && a.SourcePath != nil {
			return Backed{Path: *a.SourcePath}
		}
		return Backed{}
	}
	p.protect = ProtectedTargets(p.copies, source, p.sourceRemoved, p.removing, true)
	return p, EnsureRemovalsSpare(p.protect, p.removing, source.Agent, p.backed, false)
}

func (p subAgentPlan) preflight(row Plan) error {
	if row.Action == Copy {
		return subAgentFits(row.Target, p.agent, p.sourceRemoved)
	}
	return nil
}

// ReconcileSubAgentPreview refuses what ReconcileSubAgent would, without writing.
func ReconcileSubAgentPreview(source Locator, added, removed []model.AgentType, log output.Log) error {
	p, err := planSubAgent(source, added, removed, log)
	if err != nil {
		return err
	}
	if failures := batch.Preflight(slices.Concat(p.copies, p.deletes), p.preflight); failures != nil {
		return PreflightError("sub-agent reconcile", failures)
	}
	return nil
}

// ReconcileSubAgent copies the definition to the added agents, then removes it
// from the removed ones.
func ReconcileSubAgent(source Locator, added, removed []model.AgentType, confirm bool, log output.Log) (BatchView, error) {
	if err := EnsureReconcilable(added, removed, confirm); err != nil {
		return BatchView{}, err
	}
	p, err := planSubAgent(source, added, removed, log)
	if err != nil {
		return BatchView{}, err
	}
	log.Debugf("reconciling sub-agent '%s' with %d added and %d removed agent(s)", p.agent.Name, len(added), len(removed))
	credits := newCredits(p.removing, source.Root, p.backed)
	results, failures := batch.RunStaged(p.copies, p.deletes, p.preflight,
		func(row Plan) (present bool, err error) {
			name := p.agent.Name
			if row.Action == Copy {
				present, err = copySubAgent(row.Target, p.agent, log)
			} else {
				name = source.Name
				err = removalCredit(p.delete(source, row.Target, log), row.Target, credits)
			}
			LogOutcome(log, "sub-agent", name, row, err)
			return present, err
		},
		func(row Plan) error {
			return model.InvalidConfig("skipped delete of sub-agent '" + source.Name + "' for agent '" +
				string(row.Target.Agent) + "': a copy to another agent failed first; nothing was removed")
		})
	if failures != nil {
		return BatchView{}, PreflightError("sub-agent reconcile", failures)
	}
	return batchView(results), nil
}

func (p subAgentPlan) delete(source Locator, t Target, log output.Log) error {
	// Again, now that every copy ran: this target's file may be a new one.
	if err := EnsureRemovalsSpare(p.protect, []Target{t}, source.Agent, p.backed, false); err != nil {
		return err
	}
	m, err := loaded(t, log)
	if err != nil {
		return err
	}
	var current *string
	if a := m.SubAgent(source.Name); a != nil {
		current = a.SourcePath
	}
	shares := p.agent.SourcePath != nil && current != nil && samePath(p.agent.SourcePath, current)
	if t.Agent != source.Agent && !(p.sourceRemoved && shares) {
		_, err := m.RemoveSubAgent(source.Name, false)
		return err
	}
	_, err = m.removeSubAgent(source.Name, false, &unchanged{p.agent, len(p.copies) > 0}, func() error {
		for _, c := range p.copies {
			copied, err := loaded(c.Target, log)
			if err != nil {
				return err
			}
			if have := copied.SubAgent(p.agent.Name); have == nil || !sameContent(*have, p.agent) {
				return model.InvalidConfig("Sub-agent '" + p.agent.Name + "' changed in target '" +
					string(c.Target.Agent) + "' during reconcile; source kept")
			}
		}
		return nil
	})
	return err
}
