package manage

// Transfer and reconcile of skills: copy a skill to other agents, and drop it
// from the ones that lose it.

import (
	"errors"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/batch"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/plugins"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skills"
	"github.com/audichuang/aghub/go/internal/update"
)

// SkillEnv is what a skill flow needs from its surface.
type SkillEnv struct {
	Log output.Log
	// Probe logs an agent's availability while a link is planned; nil logs none.
	Probe func(model.AgentType)
}

// Mutation is what a skill write in the scope rooted at root ("" global) needs.
func (e SkillEnv) Mutation(root string) skills.Mutation {
	log, kind, probe := e.Log, model.GlobalOnly, e.Probe
	if root != "" {
		kind = model.ProjectOnly
	}
	if probe == nil {
		probe = func(model.AgentType) {}
	}
	return skills.Mutation{
		Scope: model.WriteScope{ProjectRoot: root}, Log: log, Probe: probe,
		Load: func(agent model.AgentType) ([]model.Skill, error) {
			r, err := load.Load(agents.Get(agent), root, kind, log)
			return r.Skills, err
		},
	}
}

// Remover is Mutation plus every agent's skills, for a removal.
func (e SkillEnv) Remover(root string) skills.Remover {
	m := e.Mutation(root)
	return skills.Remover{Mutation: m, LoadAll: func() []skills.AgentSkills {
		return AllSkills(m.Scope, m.Log)
	}}
}

// AllSkills is every agent's skills in scope, an unreadable one as empty.
func AllSkills(scope model.WriteScope, log output.Log) []skills.AgentSkills {
	kind := model.GlobalOnly
	if scope.ProjectRoot != "" {
		kind = model.ProjectOnly
	}
	var out []skills.AgentSkills
	for _, a := range load.All(kind, scope.ProjectRoot, log) {
		out = append(out, skills.AgentSkills{Agent: a.Agent, Skills: a.Skills})
	}
	return out
}

// PluginRoots may run claude, so it is read before any lock.
func PluginRoots(log output.Log) []skills.PluginRoot {
	var roots []skills.PluginRoot
	for _, r := range plugins.OwnedRoots(log) {
		roots = append(roots, skills.PluginRoot(r))
	}
	return roots
}

// loadSourceSkill is the skill a transfer or reconcile starts from, as the
// source agent discovers it.
func loadSourceSkill(env SkillEnv, source Locator) (model.Skill, error) {
	list, err := env.Mutation(source.Root).Load(source.Agent)
	if err != nil {
		return model.Skill{}, err
	}
	if i := slices.IndexFunc(list, func(s model.Skill) bool { return s.Name == source.Name }); i >= 0 {
		return list[i], nil
	}
	return model.Skill{}, model.ResourceNotFound("skill", source.Name)
}

func skillSourceFolder(s model.Skill) (string, error) {
	root := skills.Root(s)
	if root == "" {
		return "", model.InvalidConfig("Skill '" + s.Name + "' has no source path to copy from")
	}
	if !paths.Exists(root) {
		return "", model.InvalidConfig("Skill source path '" + root + "' does not exist")
	}
	return root, nil
}

// skillSlot is where target's link to a skill goes, "" when it holds none.
func SkillSlot(t Target) string {
	kind := model.GlobalOnly
	if t.Root != "" {
		kind = model.ProjectOnly
	}
	return agents.Get(t.Agent).SkillWritePath(t.Root, kind)
}

func ensureSkillSlot(t Target) error {
	if SkillSlot(t) == "" {
		return model.Unsupported("Cannot persist skill for " + string(t.Agent) + " agent")
	}
	return nil
}

// copySkill copies the skill at root to one target. Within a scope the lock is
// neither read nor written; across scopes its entry rides along, read with both
// scopes locked.
func copySkill(env SkillEnv, name, sourceRoot, root string, target Target) (skills.Installed, error) {
	m := env.Mutation(target.Root)
	if sourceRoot == target.Root || sourceRoot != "" && target.Root != "" &&
		paths.ResolveExisting(sourceRoot) == paths.ResolveExisting(target.Root) {
		return m.CopyLocal(root, target.Agent)
	}
	from := model.WriteScope{ProjectRoot: sourceRoot}
	release, err := skills.LockScopes("transfer skill", from, m.Scope)
	if err != nil {
		return skills.Installed{}, err
	}
	defer release()
	return m.CopyAcross(root, target.Agent, update.CarryLock(name, from, m.Scope))
}

func TransferSkill(env SkillEnv, source Locator, destinations []Target) (BatchView, error) {
	var none BatchView
	s, err := loadSourceSkill(env, source)
	if err != nil {
		return none, err
	}
	root, err := skillSourceFolder(s)
	if err != nil {
		return none, err
	}
	destinations = UniqueTargets(destinations)
	if err := EnsureDestinations(destinations); err != nil {
		return none, err
	}
	log := env.Log
	log.Debugf("transferring skill '%s' from '%s' to %d destination(s)", s.Name, root, len(destinations))
	results, failures := batch.Run(CopyPlans(destinations),
		func(p Plan) error { return ensureSkillSlot(p.Target) },
		func(p Plan) (bool, error) {
			added, err := copySkill(env, s.Name, source.Root, root, p.Target)
			LogOutcome(log, "skill", s.Name, p, err)
			return added.AlreadyInstalled, err
		})
	if failures != nil {
		return none, PreflightError("skill transfer", failures)
	}
	rows := make([]OperationView, len(results))
	for i, r := range results {
		rows[i] = Row(r.Target, r.Output, r.Err)
	}
	return NewBatchView(rows), nil
}

type skillPlan struct {
	env                 SkillEnv
	source              Locator
	name, root          string
	added, removed      []model.AgentType
	remover             skills.Remover
	plugins             []skills.PluginRoot
	copies, deletes     []Plan
	protect             []Protected
	keepers, unreadable []string
	preview             *skills.RemovalResponse
}

func skillBacking(t Target) Backed { return Backed{Path: SkillSlot(t)} }

func agentIDs(ids []model.AgentType) []string {
	out := []string{}
	for _, id := range ids {
		out = append(out, string(id))
	}
	return out
}

// reconcileSource falls back to another holder when the source agent no longer
// has the skill, for a request that only removes.
func (p *skillPlan) reconcileSource() (model.Skill, error) {
	s, err := loadSourceSkill(p.env, p.source)
	var coded *model.Error
	if !errors.As(err, &coded) || coded.Code != model.CodeResourceNotFound {
		return s, err
	}
	holders := p.remover.HoldersOf(p.source.Name)
	if len(holders) == 0 {
		return s, model.ResourceNotFound("skill", p.source.Name)
	}
	if len(p.added) == 0 {
		for _, agent := range p.removed {
			if !slices.Contains(holders, agent) {
				continue
			}
			other := p.source
			other.Agent = agent
			if found, err := loadSourceSkill(p.env, other); err == nil {
				return found, nil
			}
		}
	}
	var managed, off []string
	for _, h := range holders {
		if p.remover.Managed(h) {
			managed = append(managed, string(h))
		} else {
			off = append(off, string(h))
		}
	}
	hint := "Agents that still hold it: '" + strings.Join(managed, "', '") + "'. Refresh the list, or use one of them as the source."
	if len(managed) == 0 {
		hint = "Only agents disabled in aghub's settings still hold it: '" + strings.Join(off, "', '") +
			"'. To delete it, include them in the removal; to add it elsewhere, use one of them as the source."
	}
	return s, model.InvalidConfig("skill '" + p.source.Name + "' is no longer installed for source agent '" +
		string(p.source.Agent) + "' (" + p.source.Label() + "); nothing was changed. " + hint)
}

func (p *skillPlan) removal(agentList []model.AgentType, dryRun bool) (skills.RemovalResponse, error) {
	return p.remover.Remove(skills.RemovalRequest{Name: p.name, Agents: agentList, DryRun: dryRun,
		KeepsMaster: len(p.added) > 0, Plugins: p.plugins})
}

func (p *skillPlan) plan() error {
	if err := EnsureDisjoint(p.added, p.removed); err != nil {
		return err
	}
	s, err := p.reconcileSource()
	if err != nil {
		return err
	}
	p.name = s.Name
	if p.root, err = skillSourceFolder(s); err != nil {
		return err
	}
	var removing []Target
	p.copies, p.deletes, removing = ReconcilePlans(p.added, p.removed, p.source.Root)
	if len(p.deletes) > 0 {
		response, err := p.removal(p.removed, true)
		if err != nil {
			return err
		}
		for _, held := range response.Keepers {
			if !slices.Contains(response.Unreadable, held) && p.remover.Managed(held) {
				p.keepers = append(p.keepers, string(held))
			}
		}
		p.unreadable, p.preview = agentIDs(response.Unreadable), &response
	}
	p.protect = ProtectedTargets(p.copies, p.source, slices.Contains(p.removed, p.source.Agent), removing, false)
	return EnsureRemovalsSpare(p.protect, removing, p.source.Agent, skillBacking, false)
}

// sharedRefusal says why the Master has to stay for agent.
func (p *skillPlan) sharedRefusal(agent model.AgentType, stillReadFrom []string) error {
	message := "Cannot remove for this agent alone skill it reads from a location shared with other agents for " + string(agent) + " agent"
	others := slices.DeleteFunc(slices.Clone(p.keepers), func(k string) bool { return k == string(agent) })
	if len(others) > 0 {
		message += "; the shared master is still read by '" + strings.Join(others, "', '") + "'"
	}
	if len(p.copies) > 0 {
		message += "; this reconcile also adds the skill to another agent, so the shared master stays"
	}
	if len(stillReadFrom) > 0 {
		message += "; it is still served to this agent from '" + strings.Join(stillReadFrom, "', '") + "'"
	}
	if len(p.unreadable) > 0 {
		message += "; cannot verify agent '" + strings.Join(p.unreadable, "', '") +
			"' (skills directory unreadable), so the shared master must stay"
	}
	err := model.Unsupported(message)
	kind := "shared"
	target := model.RejectedTarget{Agent: string(agent), Reason: message, Kind: &kind}
	if len(stillReadFrom) > 0 {
		var removing []model.AgentType
		for _, d := range p.deletes {
			removing = append(removing, d.Target.Agent)
		}
		target.Path = &stillReadFrom[0]
		target.Readers = p.remover.SharedReaders(stillReadFrom[0], removing)
	}
	err.Rejected = []model.RejectedTarget{target}
	return err
}

// RestoredByCopy: a copy of this reconcile puts an entry where target reads.
func RestoredByCopy(remover skills.Remover, copies []Plan, target Target) bool {
	var dirs []string
	for _, c := range copies {
		store := skills.MasterStoreDir(model.WriteScope{ProjectRoot: c.Target.Root})
		if store == "" {
			continue
		}
		if slot := SkillSlot(c.Target); slot != "" {
			dirs = append(dirs, slot)
		}
		dirs = append(dirs, store)
	}
	return len(dirs) > 0 && remover.ReadsAny(target.Agent, dirs)
}

func (p *skillPlan) preflight(row Plan) error {
	if row.Action == Copy {
		return ensureSkillSlot(row.Target)
	}
	if p.preview == nil {
		return nil
	}
	return p.preview.PreflightDelete(p.name, row.Target.Agent, RestoredByCopy(p.remover, p.copies, row.Target), p.sharedRefusal)
}

func newSkillPlan(env SkillEnv, source Locator, added, removed []model.AgentType) *skillPlan {
	p := &skillPlan{env: env, source: source, added: added, removed: removed, remover: env.Remover(source.Root)}
	if len(removed) > 0 {
		p.plugins = PluginRoots(p.remover.Log)
	}
	return p
}

func PreviewReconcileSkill(env SkillEnv, source Locator, added, removed []model.AgentType) error {
	p := newSkillPlan(env, source, added, removed)
	if err := p.plan(); err != nil {
		return err
	}
	if failures := batch.Preflight(slices.Concat(p.copies, p.deletes), p.preflight); len(failures) > 0 {
		return PreflightError("skill reconcile", failures)
	}
	return nil
}

// copyRow copies to one target and, when the source is to lose the skill, proves
// the content landed first.
func (p *skillPlan) copyRow(row Plan) (bool, error) {
	m := p.env.Mutation(row.Target.Root)
	release, err := m.Lock("reconcile skill copy")
	if err != nil {
		return false, err
	}
	defer release()
	added, err := copySkill(p.env, p.name, p.source.Root, p.root, row.Target)
	if err != nil {
		return false, err
	}
	if slices.Contains(p.removed, p.source.Agent) && !added.CreatedMaster {
		if why := p.unproven(m, row.Target.Agent); why != "" {
			skills.Rollback(p.name, m.Scope, added.CreatedDirs, false)
			return false, model.InvalidConfig("refusing to remove '" + p.name + "' from the source: " + why)
		}
	}
	return added.AlreadyInstalled, nil
}

// unproven says why target is not shown to hold the source content, "" when it
// is.
func (p *skillPlan) unproven(m skills.Mutation, target model.AgentType) string {
	cannot := func(reason string) string {
		return "aghub cannot PROVE the target now holds the source content — " + reason +
			". It will not remove content it cannot account for. Drop the --remove, or copy the folder yourself and verify it."
	}
	list, err := m.Load(target)
	if err != nil {
		return cannot("the target's config could not be read")
	}
	i := slices.IndexFunc(list, func(s model.Skill) bool { return s.Name == p.name })
	if i < 0 {
		return cannot("the target does not report holding it at all")
	}
	recorded := list[i].CanonicalPath
	if recorded == nil {
		recorded = list[i].SourcePath
	}
	if recorded == nil {
		return cannot("the target's entry records no path")
	}
	path := *recorded
	if rest, ok := strings.CutPrefix(path, "~/"); ok && paths.Home() != "" {
		path = paths.Join(paths.Home(), rest)
	}
	cut := strings.LastIndexAny(path, "/\\")
	if cut < 0 {
		return cannot("the target's recorded path has no directory")
	}
	want, errSource := skill.FolderHashCoveringAll(p.root)
	got, errTarget := skill.FolderHashCoveringAll(path[:cut])
	switch {
	case errSource == nil && errTarget == nil && want == got:
		return ""
	case errSource == nil && errTarget == nil:
		return "the target already holds a same-named skill (an existing .aghub master) whose content differs from the source, " +
			"and aghub preserves an existing master rather than overwriting it — so the copy did not carry the source content " +
			"over. Reconcile the master first, or drop the --remove."
	case errors.Is(errSource, skill.ErrUncovered) || errors.Is(errTarget, skill.ErrUncovered):
		return cannot("the skill folder contains symbolic links, special files or a .git/node_modules directory, which the " +
			"npx-compatible folder hash deliberately does not cover — so two folders differing only there compare EQUAL")
	}
	return cannot("the folder could not be hashed (it may exceed the file or size bounds the lock format allows)")
}

func ReconcileSkill(env SkillEnv, source Locator, added, removed []model.AgentType, confirm bool) (BatchView, error) {
	var none BatchView
	if err := EnsureReconcilable(added, removed, confirm); err != nil {
		return none, err
	}
	p := newSkillPlan(env, source, added, removed)
	release, err := p.remover.Lock("reconcile skill")
	if err != nil {
		return none, err
	}
	defer release()
	if err := p.plan(); err != nil {
		return none, err
	}
	log := p.remover.Log
	log.Debugf("reconciling skill '%s' with %d added and %d removed agent(s)", p.name, len(added), len(removed))
	results, failures := batch.RunStaged(p.copies, p.deletes, p.preflight,
		func(row Plan) (bool, error) {
			if row.Action == Delete {
				return false, EnsureRemovalsSpare(p.protect, []Target{row.Target}, source.Agent, skillBacking, false)
			}
			present, err := p.copyRow(row)
			LogOutcome(log, "skill", p.name, row, err)
			return present, err
		},
		func(row Plan) error {
			return model.InvalidConfig("skipped delete of skill '" + p.name + "' for agent '" + string(row.Target.Agent) +
				"': a copy to another agent failed first; nothing was removed")
		})
	if failures != nil {
		return none, PreflightError("skill reconcile", failures)
	}

	// One removal for every delete the copies cleared.
	var cleared []model.AgentType
	for _, r := range results {
		if r.Target.Action == Delete && r.Err == nil {
			cleared = append(cleared, r.Target.Target.Agent)
		}
	}
	var response *skills.RemovalResponse
	if len(cleared) > 0 {
		done, err := p.removal(cleared, false)
		if err == nil {
			response = &done
		}
		for i, r := range results {
			if r.Target.Action != Delete || r.Err != nil {
				continue
			}
			if results[i].Err = err; err == nil {
				results[i].Err = done.DeleteResult(p.name, r.Target.Target.Agent, p.sharedRefusal)
			}
		}
	}
	rows := make([]OperationView, len(results))
	for i, r := range results {
		if r.Target.Action == Delete {
			LogOutcome(log, "skill", p.name, r.Target, r.Err)
		}
		rows[i] = Row(r.Target, r.Output, r.Err)
	}
	if response == nil {
		return NewBatchView(rows), nil
	}
	held := response.Holders()
	for i, r := range results {
		if r.Target.Action != Delete {
			continue
		}
		rows[i].Outcome = response.Outcome(r.Target.Target.Agent)
		if held != nil {
			rows[i].StillReadBy, rows[i].StillReadByManaged, rows[i].StillReadByUnmanaged = held.All, held.Managed, held.Unmanaged
		}
	}
	return NewBatchView(rows), nil
}
