package skills

// Deleting one skill by name for a set of agents: every row is planned before
// anything is written, so the answer does not depend on the order of the list.

import (
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/batch"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// The outcome values of a removal, the same on every surface.
const (
	removalPreview = "preview"
	removalRemoved = "removed"
	removalAbsent  = "absent"
	removalPartial = "partial"
	removalKept    = "kept"
)

// RemovalRequest asks to remove the skill Name for Agents.
type RemovalRequest struct {
	Name              string
	Agents            []model.AgentType
	DryRun, AllAgents bool
	// KeepsMaster: the same operation adds the skill elsewhere (a reconcile).
	KeepsMaster bool
	// Plugins is read by the caller before any lock: listing may run claude.
	Plugins []PluginRoot
}

// RemovalRow is one agent's part of a removal.
type RemovalRow struct {
	Agent                         model.AgentType
	Err                           error
	verdict                       verdict
	outcome                       string
	message                       string // Err as this row words it
	loadError                     bool
	stillReadFrom, paths, skipped []string
	executed, needsConfirm        bool
}

// RemovalResponse is what a removal did or would do.
type RemovalResponse struct {
	Rows                []RemovalRow
	Keepers, Unreadable []model.AgentType
	prune               PruneStatus
	// managed rereads the settings on every call, as each warning of an
	// unreadable file is observable.
	managed                             func(model.AgentType) bool
	masterReclaimed, wouldReclaimMaster bool
}

func rowFrom(agent model.AgentType, out removalOutcome, dryRun bool) RemovalRow {
	row := RemovalRow{Agent: agent, verdict: out.verdict, paths: out.plan.paths, skipped: out.plan.skipped,
		executed: out.executed, needsConfirm: out.plan.needsConfirm, stillReadFrom: out.plan.stillReadFrom}
	if len(row.stillReadFrom) == 0 && out.verdict.kind == verdictKept {
		row.stillReadFrom = out.verdict.held
	}
	switch {
	case out.verdict.masterKept() && (len(out.plan.paths) == 0 || !out.executed):
		row.outcome = removalKept
	case out.executed && len(out.failed) > 0:
		row.outcome = removalPartial
	case out.executed:
		row.outcome = removalRemoved
	case out.absent:
		row.outcome = removalAbsent
	case dryRun:
		row.outcome = removalPreview
	default:
		row.outcome = removalAbsent
	}
	return row
}

func absentRow(agent model.AgentType) RemovalRow {
	return RemovalRow{Agent: agent, verdict: verdict{kind: verdictAbsent}, outcome: removalAbsent}
}

func errorRow(agent model.AgentType, err error) RemovalRow {
	row := absentRow(agent)
	row.Err, row.message = err, err.Error()
	return row
}

func wireCode(err error) string {
	var coded *model.Error
	if errors.As(err, &coded) {
		return coded.Code
	}
	return model.CodeCLI
}

func notFound(err error) bool { return err != nil && wireCode(err) == model.CodeResourceNotFound }

func find(list []model.Skill, name string) *model.Skill {
	if i := slices.IndexFunc(list, func(s model.Skill) bool { return s.Name == name }); i >= 0 {
		return &list[i]
	}
	return nil
}

// skillFor picks the skill a removal is about. Under --all-agents a Master no
// agent reads counts too.
func (r Remover) skillFor(loaded []model.Skill, name string, allAgents bool) (model.Skill, error) {
	found := find(loaded, name)
	if !allAgents {
		if found != nil {
			return *found, nil
		}
		return model.Skill{}, model.ResourceNotFound("skill", name)
	}
	var orphan *model.Skill
	if store := MasterStoreDir(r.Scope); store != "" {
		masters, err := masterSkills(store)
		if err != nil {
			return model.Skill{}, err
		}
		masters = slices.DeleteFunc(masters, func(s model.Skill) bool { return s.Name != name })
		switch {
		case len(masters) == 1:
			if masters[0].CanonicalPath == nil {
				masters[0].CanonicalPath = masters[0].SourcePath
			}
			orphan = &masters[0]
		case len(masters) > 1:
			source := func(s model.Skill) string {
				if s.SourcePath == nil {
					return "<unknown>"
				}
				return paths.Shown(*s.SourcePath)
			}
			return model.Skill{}, model.InvalidConfig("skill '" + name + "' has two Masters in " + paths.Native(store) + ": '" +
				source(masters[0]) + "' and '" + source(masters[1]) + "'. Remove or rename one of them, then re-run.")
		}
	}
	if found != nil {
		return *found, nil
	}
	for _, other := range r.LoadAll() {
		if s := find(other.Skills, name); s != nil {
			r.Log.Debugf("using '%s' skill from agent '%s' for all-agent removal", name, other.Agent)
			return *s, nil
		}
	}
	if orphan != nil {
		return *orphan, nil
	}
	return model.Skill{}, model.ResourceNotFound("skill", name)
}

// planned removes (or previews removing) name for agent, whose loaded skills
// are given. requested is every agent the request authorizes to lose it, prior
// what earlier rows of the batch take.
func (r Remover) planned(loaded []model.Skill, agent model.AgentType, name string, allAgents, dryRun bool,
	requested []model.AgentType, prior []string) (removalOutcome, error) {
	return r.plannedAt(loaded, agent, name, "", allAgents, dryRun, requested, prior)
}

// plannedAt is planned for the one place at the skill was found, "" for the
// agent's own directory.
func (r Remover) plannedAt(loaded []model.Skill, agent model.AgentType, name, at string, allAgents, dryRun bool,
	requested []model.AgentType, prior []string) (removalOutcome, error) {
	var none removalOutcome
	// Taken first when executing: the lookup and the sweep both decide what
	// goes. A dry run takes none.
	if !dryRun {
		held, err := r.guard("remove skill")
		if err != nil {
			return none, err
		}
		defer held.Release()
		if loaded, err = r.Load(agent); err != nil {
			return none, err
		}
	}
	s, err := r.skillFor(loaded, name, allAgents)
	if err != nil {
		return none, err
	}
	dirs := allSkillDirs(r.root(), r.resources())
	roots := allowedRoots(dirs, r.root())
	ownDir := referrerDir(agent, r.Scope)
	if at != "" {
		if ownDir, err = r.readDirOf(at, s, name, requested, roots); err != nil {
			return none, err
		}
	}
	plan := r.plan(s, ownDir, dirs, allAgents, requested)
	readDirs := dirs
	if !allAgents {
		readDirs = readPaths(agent, r.root(), r.resources())
	}
	v := r.evaluate(&plan, s.Name, readDirs, prior, dirs, allAgents, requested)
	return r.settle(plan, v, !dryRun, allAgents, agent, roots, name, requested...)
}

// holders are the agents that discover name, an unreadable one included. With
// deleting, only what would be left counts.
func (r Remover) holders(name string, deleting []string) (holders, unreadable []model.AgentType) {
	doomed := make([]string, len(deleting))
	for i, path := range deleting {
		doomed[i] = entryIdentity(path)
	}
	for _, d := range agents.All {
		found, err := ReadDirs(readPaths(d.ID, r.root(), r.resources()))
		if err != nil {
			r.Log.Warnf("cannot read agent '%s' skills, counting it as a holder of '%s': %s", d.ID, name,
				strings.TrimPrefix(err.Error(), "IO error: "))
			holders, unreadable = append(holders, d.ID), append(unreadable, d.ID)
			continue
		}
		if slices.ContainsFunc(found, func(s model.Skill) bool {
			if s.Name != name {
				return false
			}
			entry, ok := discoveredEntry(s)
			if len(deleting) == 0 || !ok {
				return true
			}
			id, real := entryIdentity(entry), paths.ResolveExisting(entry)
			return !slices.ContainsFunc(doomed, func(d string) bool { return paths.Within(id, d) || paths.Within(real, d) })
		}) {
			holders = append(holders, d.ID)
		}
	}
	return holders, unreadable
}

// sharedFirst orders the rows by how many agents read the slot each writes.
func (r Remover) sharedFirst(targets []model.AgentType) []model.AgentType {
	// One target reads no settings, so it warns nothing.
	if len(targets) < 2 {
		return slices.Clone(targets)
	}
	readers := map[model.AgentType]int{}
	for _, agent := range targets {
		if dir := referrerDir(agent, r.Scope); dir != "" {
			readers[agent] = r.slotReaders(dir)
		}
	}
	order := slices.Clone(targets)
	slices.SortStableFunc(order, func(a, b model.AgentType) int { return readers[b] - readers[a] })
	return order
}

type removalTargets struct {
	holders, unreadable, agents []model.AgentType
	exhaustive                  bool
}

func (r Remover) targets(request RemovalRequest) removalTargets {
	var t removalTargets
	if !request.KeepsMaster {
		t.holders, t.unreadable = r.holders(request.Name, nil)
	}
	t.agents = request.Agents
	if len(request.Agents) == 0 && request.AllAgents {
		t.agents = nil
		for _, agent := range t.holders {
			if !slices.Contains(r.disabled(), agent) {
				t.agents = append(t.agents, agent)
			}
		}
	}
	t.exhaustive = !request.KeepsMaster && (request.AllAgents || len(t.holders) > 0 &&
		!slices.ContainsFunc(t.holders, func(h model.AgentType) bool { return !slices.Contains(t.agents, h) }))
	return t
}

type pluginProbe struct {
	agent model.AgentType
	paths []string // what the row discovers and would delete
}

type plannedRows struct {
	rows                   []RemovalRow
	failures, loadFailures []RemovalRow
	probes                 []pluginProbe
}

// needsConfirmAlone is what this row would ask for without the batch.
func (r Remover) needsConfirmAlone(loaded []model.Skill, agent model.AgentType, name string, targets []model.AgentType,
	prior []string, otherwise bool) bool {
	out, err := r.planned(loaded, agent, name, false, true, targets, prior)
	if err != nil {
		return otherwise
	}
	return out.plan.needsConfirm
}

func scopeName(scope model.WriteScope) string {
	if scope.ProjectRoot == "" {
		return "global"
	}
	return "project"
}

func (r Remover) holdsSkills(agent model.AgentType) bool {
	d := agents.Get(agent)
	if r.root() == "" {
		return d.GlobalSkills != nil
	}
	return d.ProjectSkills != nil
}

// planRows previews every row. canCredit lets a row count what earlier ones
// take, seeded with nothing: rows are planned against the untouched disk.
func (r Remover) planRows(request RemovalRequest, t removalTargets, order []model.AgentType, canCredit, wantConfirm bool) plannedRows {
	var out plannedRows
	var taken []string
	name := request.Name
	for _, agent := range order {
		if !r.holdsSkills(agent) {
			out.failures = append(out.failures, errorRow(agent, model.Unsupported(
				"Cannot remove for this agent alone no "+scopeName(r.Scope)+" skill config for "+string(agent)+" agent")))
			continue
		}
		loaded, err := r.Load(agent)
		if err != nil {
			out.loadFailures = append(out.loadFailures, errorRow(agent, err))
			continue
		}
		probe := pluginProbe{agent: agent}
		if s := find(loaded, name); s != nil {
			if root := Root(*s); root != "" {
				probe.paths = []string{root}
			}
		}
		exhaustive := t.exhaustive && slices.Contains(t.holders, agent)
		result, err := r.planned(loaded, agent, name, exhaustive || request.AllAgents, true, t.agents, taken)
		if err == nil {
			probe.paths = append(probe.paths, result.plan.paths...)
		}
		out.probes = append(out.probes, probe)
		switch {
		case err == nil:
			needs := result.plan.needsConfirm
			if wantConfirm && exhaustive && !request.AllAgents {
				needs = r.needsConfirmAlone(loaded, agent, name, t.agents, taken, needs)
			}
			row := rowFrom(agent, result, request.DryRun)
			row.needsConfirm = needs
			out.rows = append(out.rows, row)
			if result.verdict.kind == verdictRefused {
				out.failures = append(out.failures, errorRow(agent, r.refusedError(result.verdict, request.AllAgents, agent,
					[]model.AgentType{agent}, request.Agents)))
			} else if canCredit {
				taken = append(taken, result.plan.paths...)
			}
		case notFound(err):
			out.rows = append(out.rows, rowFrom(agent, r.noop(name), request.DryRun))
		default:
			out.failures = append(out.failures, errorRow(agent, err))
		}
	}
	return out
}

func refusePluginOwned(request RemovalRequest, targets []model.AgentType, probes []pluginProbe) error {
	if len(request.Plugins) == 0 {
		return nil
	}
	for _, agent := range targets {
		for _, probe := range probes {
			if probe.agent != agent {
				continue
			}
			for _, path := range probe.paths {
				if err := RefuseOwned(request.Plugins, path, request.Name, "delete"); err != nil {
					return err
				}
			}
			break
		}
	}
	return nil
}

// checkUnreadable refuses to collect the Master while an agent that may hold it
// cannot be read.
func (r Remover) checkUnreadable(name string, t removalTargets) error {
	if !t.exhaustive || len(t.unreadable) == 0 {
		return nil
	}
	var list []string
	for _, d := range agents.All {
		if !slices.Contains(t.unreadable, d.ID) {
			continue
		}
		dirs := readPaths(d.ID, r.root(), r.resources())
		var failing []string
		for _, dir := range dirs {
			if _, err := paths.ReadDir(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
				failing = append(failing, dir)
			}
		}
		if len(failing) == 0 {
			failing = dirs
		}
		entry := string(d.ID)
		if joined := strings.Join(failing, ", "); joined != "" {
			entry += " (" + paths.Native(joined) + ")"
		}
		list = append(list, entry)
	}
	return model.InvalidConfig("cannot decide whether removing '" + name + "' leaves the shared .aghub master unread: agent(s) '" +
		strings.Join(list, "', '") + "' could not be read (skills directory unreadable), and an agent aghub cannot read may still " +
		"be holding it — naming it in --remove cannot authorize a collection this run is unable to carry out on it. " +
		"Fix or remove those configs, then re-run.")
}

func (r Remover) masterPath(name string) string {
	if store := MasterStoreDir(r.Scope); store != "" {
		return paths.Join(store, sanitize.Name(name))
	}
	return ""
}

// stored reports whether the store has a Master of that name.
func (r Remover) stored(name string) bool {
	master := r.masterPath(name)
	if master == "" || isLink(master) || !paths.IsDir(master) {
		return false
	}
	parsed, err := skill.Parse(master)
	return err != nil || parsed.Name == name
}

// storedRow answers for a skill that no agent reads and the store still has: not
// "nothing to remove", as an older build could take the links and then fail on
// the Master.
func (r Remover) storedRow(agent model.AgentType, name string) RemovalRow {
	master := r.masterPath(name)
	row := RemovalRow{Agent: agent, verdict: verdict{kind: verdictPartial}, outcome: removalPartial, skipped: []string{master}}
	row.message = "no agent reads skill '" + name + "', but it is still stored at " + paths.Native(master)
	if _, err := skill.Parse(master); err != nil {
		row.message += "; its SKILL.md cannot be read, so remove that folder by hand"
	} else {
		row.message += "; delete it for every agent (--all-agents) to remove it"
	}
	row.Err = model.InvalidConfig(row.message)
	r.Log.Warnf("%s", row.message)
	return row
}

func union(rows []RemovalRow) []string {
	var out []string
	for _, row := range rows {
		for _, p := range row.paths {
			out = addPath(out, p)
		}
	}
	return out
}

// Remove is the one entry to deleting a skill by name for several agents.
func (r Remover) Remove(request RemovalRequest) (RemovalResponse, error) {
	var none RemovalResponse
	name := request.Name
	t := r.targets(request)
	order := r.sharedFirst(t.agents)
	planned := r.planRows(request, t, order, !t.exhaustive && len(t.unreadable) == 0, true)
	if err := refusePluginOwned(request, t.agents, planned.probes); err != nil {
		return none, err
	}
	if err := r.checkUnreadable(name, t); err != nil {
		return none, err
	}
	done := func(out RemovalResponse) (RemovalResponse, error) {
		out.Unreadable = t.unreadable
		if len(out.Keepers) > 0 {
			out.managed = r.Managed
		}
		return out, nil
	}
	if len(t.agents) == 0 {
		return done(RemovalResponse{Keepers: t.holders})
	}

	if request.DryRun {
		master := r.masterPath(name)
		orphan := !request.KeepsMaster && len(t.holders) == 0 && r.stored(name)
		kept := false
		var out RemovalResponse
		for _, agent := range t.agents {
			row := absentRow(agent)
			if i := slices.IndexFunc(planned.rows, func(p RemovalRow) bool { return p.Agent == agent }); i >= 0 {
				row = planned.rows[i]
			}
			same := func(p RemovalRow) bool { return p.Agent == agent }
			var failed *RemovalRow
			if i := slices.IndexFunc(planned.loadFailures, same); i >= 0 {
				failed, row.loadError = &planned.loadFailures[i], true
			} else if i := slices.IndexFunc(planned.failures, same); i >= 0 {
				failed = &planned.failures[i]
			}
			if failed != nil {
				row.Err = failed.Err
				row.message = "delete " + string(agent) + " (" + scopeName(r.Scope) + "): " + failed.Err.Error()
			} else if orphan && (row.verdict.kind == verdictAbsent || row.verdict.kind == verdictLockOnly) {
				row, kept = r.storedRow(agent, name), true
			}
			out.Rows = append(out.Rows, row)
		}
		removing := union(out.Rows)
		if !request.KeepsMaster && !kept && !slices.ContainsFunc(out.Rows, func(row RemovalRow) bool { return row.verdict.masterKept() }) {
			out.prune = r.previewPrune(removing)
		}
		out.Keepers, _ = r.holders(name, removing)
		out.wouldReclaimMaster = t.exhaustive && !kept && master != "" && paths.Exists(master)
		return done(out)
	}

	if len(planned.failures) > 0 {
		unsupported := true
		var lines []string
		var rejected []model.RejectedTarget // only the API answers with these
		for _, f := range planned.failures {
			unsupported = unsupported && wireCode(f.Err) == model.CodeUnsupportedOperation
			lines = append(lines, "delete "+string(f.Agent)+" ("+scopeName(r.Scope)+"): "+f.Err.Error())
			target := model.RejectedTarget{Agent: string(f.Agent)}
			var coded *model.Error
			if errors.As(f.Err, &coded) && len(coded.Rejected) > 0 {
				target = coded.Rejected[0]
				target.Agent = string(f.Agent)
			}
			target.Reason = f.Err.Error()
			rejected = append(rejected, target)
		}
		message := "skill removal preflight failed; no removal was performed (nothing was written): " + strings.Join(lines, "; ")
		failure := model.InvalidConfig(message)
		if unsupported {
			failure = model.Unsupported(message)
		}
		failure.Rejected = rejected
		return none, failure
	}
	beforeCommit()
	out, err := r.commit(request)
	if err != nil {
		return none, err
	}
	return done(out)
}

// beforeCommit is where a test changes the disk between preflight and commit.
var beforeCommit = func() {}

// commit re-resolves and executes under one mutation lock.
func (r Remover) commit(request RemovalRequest) (RemovalResponse, error) {
	var none, out RemovalResponse
	name := request.Name
	held, err := r.guard("remove skill batch")
	if err != nil {
		return none, err
	}
	defer held.Release()

	master := r.masterPath(name)
	hadMaster := master != "" && paths.Exists(master)
	t := r.targets(request)
	// The last link went, then the run was killed: this one finishes the job.
	if len(t.holders) == 0 && slices.Contains(putBack, master) && !request.KeepsMaster {
		request.AllAgents = true
		t = r.targets(request)
	}
	order := r.sharedFirst(t.agents)
	if len(request.Plugins) > 0 {
		planned := r.planRows(request, t, order, false, false)
		if err := refusePluginOwned(request, t.agents, planned.probes); err != nil {
			return none, err
		}
	}
	if err := r.checkUnreadable(name, t); err != nil {
		return none, err
	}

	credits := batch.NewCredits(t.agents, func(agent model.AgentType) (batch.Backing, bool) {
		loaded, err := r.Load(agent)
		if err != nil {
			return batch.Backing{}, false
		}
		s := find(loaded, name)
		if s == nil || Root(*s) == "" {
			return batch.Backing{}, false
		}
		return batch.BackingOf(Root(*s)), true
	})

	var results []RemovalRow
	var pruned []string
	for _, agent := range order {
		loaded, err := r.Load(agent)
		if err != nil {
			row := errorRow(agent, err)
			row.loadError = true
			results = append(results, row)
			continue
		}
		exhaustive := t.exhaustive && slices.Contains(t.holders, agent)
		var alone *bool
		if exhaustive && !request.AllAgents {
			if preview, err := r.planned(loaded, agent, name, false, true, t.agents, nil); err == nil {
				alone = &preview.plan.needsConfirm
			}
		}
		result, err := r.planned(loaded, agent, name, exhaustive || request.AllAgents, false, t.agents, nil)
		switch {
		case err == nil:
			if result.executed {
				credits.Credit(agent)
				if result.prune.Error != "" {
					pruned = append(pruned, result.prune.Pruned...)
					out.prune = PruneStatus{Error: result.prune.Error, Pruned: append([]string{}, pruned...)}
				} else if result.prune.Pruned != nil {
					for _, key := range result.prune.Pruned {
						if !slices.Contains(pruned, key) {
							pruned = append(pruned, key)
						}
					}
					out.prune.Pruned = append([]string{}, pruned...)
				}
			}
			row := rowFrom(agent, result, request.DryRun)
			if alone != nil {
				row.needsConfirm = *alone
			}
			if len(result.failed) > 0 {
				failure := model.InvalidConfig("failed to remove skill '" + name + "' for agent '" + string(agent) + "': " +
					strconv.Itoa(len(result.failed)) + " path(s) could not be deleted: " + paths.Native(strings.Join(result.failed, ", ")))
				row.verdict.kind, row.outcome = verdictPartial, removalPartial
				row.Err = failure
				// The row words the failure without the error's own prefix.
				row.message = strings.TrimPrefix(failure.Error(), "Invalid configuration: ")
			}
			results = append(results, row)
		case notFound(err) && credits.AlreadyTaken(agent):
			results = append(results, RemovalRow{Agent: agent, verdict: verdict{kind: verdictRemoved}, outcome: removalRemoved})
		case notFound(err) && !request.KeepsMaster && len(t.holders) == 0 && r.stored(name):
			results = append(results, r.storedRow(agent, name))
		case notFound(err):
			row := rowFrom(agent, r.noop(name), request.DryRun)
			row.Err, row.message = err, err.Error()
			results = append(results, row)
		default:
			results = append(results, errorRow(agent, err))
		}
	}

	for _, agent := range t.agents {
		row := absentRow(agent)
		if i := slices.IndexFunc(results, func(p RemovalRow) bool { return p.Agent == agent }); i >= 0 {
			row = results[i]
		}
		out.Rows = append(out.Rows, row)
	}
	// Nothing on disk for any row: the lock may still name it.
	if !request.KeepsMaster && len(out.Rows) > 0 && !slices.ContainsFunc(out.Rows, func(row RemovalRow) bool {
		return row.verdict.kind != verdictAbsent && row.verdict.kind != verdictLockOnly || row.Err != nil && !notFound(row.Err)
	}) {
		out.prune = PruneScope(r.resources(), r.root())
	}
	out.masterReclaimed = t.exhaustive && hadMaster && !paths.Exists(master) &&
		!slices.ContainsFunc(results, func(row RemovalRow) bool { return row.verdict.kind == verdictPartial })
	out.Keepers, _ = r.holders(name, nil)
	return out, nil
}

// ── views ───────────────────────────────────────────────────────────────────

// RemovalView is the wire shape of one removal.
type RemovalView struct {
	Success      bool     `json:"success"`
	DryRun       bool     `json:"dry_run"`
	Executed     bool     `json:"executed"`
	NeedsConfirm bool     `json:"needs_confirm"`
	Paths        []string `json:"paths"`
	Skipped      []string `json:"skipped"`
	DeletedPath  *string  `json:"deleted_path"`
	Outcome      string   `json:"outcome"`
}

// DeletePayload is what `delete skills` answers for one agent.
type DeletePayload struct {
	RemovalView
	Type string `json:"type"`
	Name string `json:"name"`
	PruneStatus
}

type rowPayload struct {
	RemovalView
	Type          string   `json:"type"`
	Name          string   `json:"name"`
	Code          *string  `json:"code"`
	StillReadFrom []string `json:"still_read_from,omitempty"`
	*HolderKeys
	MasterReclaimed    bool `json:"master_reclaimed"`
	WouldReclaimMaster bool `json:"would_reclaim_master,omitempty"`
	PruneStatus
}

// HolderKeys are the agents that still read a skill.
type HolderKeys struct {
	All       []string `json:"still_read_by"`
	Managed   []string `json:"still_read_by_managed"`
	Unmanaged []string `json:"still_read_by_unmanaged"`
}

// Holders splits the agents that still read the skill; nil when none does.
func (resp RemovalResponse) Holders() *HolderKeys {
	if len(resp.Keepers) == 0 {
		return nil
	}
	out := &HolderKeys{Managed: []string{}, Unmanaged: []string{}}
	for _, agent := range resp.Keepers {
		out.All = append(out.All, string(agent))
		if resp.managed(agent) {
			out.Managed = append(out.Managed, string(agent))
		} else {
			out.Unmanaged = append(out.Unmanaged, string(agent))
		}
	}
	return out
}

func strs(list []string) []string { return append([]string{}, list...) }

// absentNoop: deleting what is already gone is a success.
func (row RemovalRow) absentNoop() bool {
	return (row.verdict.kind == verdictAbsent || row.verdict.kind == verdictLockOnly) && notFound(row.Err)
}

// Batch is the multi-agent envelope.
func (resp RemovalResponse) Batch(name string, dryRun bool) (batch.AgentView, error) {
	view := batch.AgentView{Results: []batch.AgentRow{}}
	for _, row := range resp.Rows {
		ok := row.absentNoop() || row.Err == nil && row.verdict.kind != verdictPartial
		if ok {
			view.SuccessCount++
		} else {
			view.FailedCount++
		}
		outcome := row.outcome
		entry := batch.AgentRow{Agent: string(row.Agent), OK: ok, Outcome: &outcome}
		payload := rowPayload{
			RemovalView: RemovalView{Success: ok, DryRun: dryRun, Executed: row.executed, NeedsConfirm: row.needsConfirm,
				Paths: strs(row.paths), Skipped: strs(row.skipped), Outcome: row.outcome},
			Type: "skill", Name: name, StillReadFrom: row.stillReadFrom, HolderKeys: resp.Holders(),
			PruneStatus: resp.prune,
		}
		if row.executed && len(row.paths) > 0 {
			payload.DeletedPath = &row.paths[0]
		}
		if row.Err != nil && !row.absentNoop() {
			code, message := wireCode(row.Err), row.message
			payload.Code, entry.Code, entry.Error = &code, &code, &message
		}
		if dryRun {
			payload.WouldReclaimMaster = resp.wouldReclaimMaster
		} else {
			payload.MasterReclaimed = resp.masterReclaimed
		}
		var err error
		if entry.Output, err = output.Marshal(payload); err != nil {
			return view, err
		}
		view.Results = append(view.Results, entry)
	}
	return view, nil
}

// Refusal is the message of the first refused row, and whether there is one.
func (resp RemovalResponse) Refusal() (string, bool) {
	i := slices.IndexFunc(resp.Rows, func(row RemovalRow) bool { return row.verdict.kind == verdictRefused })
	if i < 0 {
		return "", false
	}
	return resp.Rows[i].message, true
}

// Single folds the rows into the one answer of a single-agent delete.
func (resp RemovalResponse) Single(name string, dryRun bool) (DeletePayload, error) {
	view, err := resp.fold(dryRun)
	if err != nil {
		return DeletePayload{}, err
	}
	resp.Holders() // not on this wire, but it reads the settings
	return DeletePayload{RemovalView: view, Type: "skill", Name: name, PruneStatus: resp.prune}, nil
}

func (resp RemovalResponse) fold(dryRun bool) (RemovalView, error) {
	outcomes := map[string]bool{}
	failed, partial := false, false
	for _, row := range resp.Rows {
		outcomes[row.outcome] = true
		failed = failed || row.Err != nil
		partial = partial || row.verdict.kind == verdictPartial
	}
	removed := outcomes[removalRemoved]
	view := RemovalView{DryRun: dryRun, Paths: []string{}, Skipped: []string{}}
	for _, row := range resp.Rows {
		refusedPreview := dryRun && row.verdict.kind == verdictRefused
		if row.Err != nil && !row.absentNoop() && !refusedPreview && row.verdict.kind != verdictPartial && (dryRun || !removed) {
			return RemovalView{}, row.Err
		}
		view.Executed = view.Executed || row.executed
		view.NeedsConfirm = view.NeedsConfirm || row.needsConfirm
	}
	for _, row := range resp.Rows {
		for _, p := range row.paths {
			if !slices.Contains(view.Paths, p) {
				view.Paths = append(view.Paths, p)
			}
		}
		for _, p := range row.skipped {
			if !slices.Contains(view.Skipped, p) {
				view.Skipped = append(view.Skipped, p)
			}
		}
	}
	if view.Executed && len(view.Paths) > 0 {
		view.DeletedPath = &view.Paths[0]
	}
	switch {
	case outcomes[removalPartial] || !dryRun && removed && (outcomes[removalKept] || failed):
		view.Outcome = removalPartial
	case removed:
		view.Outcome = removalRemoved
	case outcomes[removalPreview]:
		view.Outcome = removalPreview
	case outcomes[removalKept] || len(resp.Rows) == 0 && len(resp.Keepers) > 0:
		view.Outcome = removalKept
	default:
		view.Outcome = removalAbsent
	}
	view.Success = view.Outcome != removalPartial && !partial
	return view, nil
}
