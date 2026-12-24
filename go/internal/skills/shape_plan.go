package skills

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/settings"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// The planning half of `repair`: what would be done about every Referrer of one
// skill. It reads the disk and writes nothing, so a preview and a commit can
// only agree.

type repairAction int

const (
	actLeave        repairAction = iota // correct, or not granted and not owed
	actAdopt                            // this real directory becomes the Master
	actCreate                           // grant an agent that reads the skill today
	actRelink                           // a wrong link is pointed at the Master
	actQuarantine                       // compare a fork with the Master, then move it aside
	actLeaveForeign                     // content aghub did not install: report only
	actUnlink                           // detach a stale link from a read-only dir
	actRefuse                           // nothing may be written until someone looks
)

type refuseKind int

const (
	refuseAliasedMaster refuseKind = iota
	refuseMasterIsLink
	refuseMasterIsNotADir
	refuseReferrerIsNotADir
	refuseMasterMissing
	refuseUnreadableCompat
	refuseGitTracked
	refuseGitUndecided
)

type plannedReferrer struct {
	agents []model.AgentType // everyone resolving to this path
	path   string
	shape  Shape
	via    string // the intermediate link of a ShapeChain
	action repairAction
	refuse refuseKind
	// tracked lists every path git tracks, for refuseGitTracked.
	tracked []string
	shared  bool // the .agents/skills slot
}

// repairPlan is ordered as execution applies it: the adoption, the private
// Referrers, the shared slot (the only destructive step), then the detaches.
type repairPlan struct {
	name, safe, master string
	masterExists       bool
	rows               []plannedReferrer
	scope              model.WriteScope
}

// agentDirs are one agent's skills dirs in a scope.
type agentDirs struct {
	id    model.AgentType
	write string // "" when the agent cannot hold a skill here
	read  []string
}

func roster(scope model.WriteScope) []agentDirs {
	out := make([]agentDirs, 0, len(agents.All))
	for _, d := range agents.All {
		out = append(out, agentDirs{d.ID, d.SkillWritePath(scope.ProjectRoot, resourceScope(scope)),
			d.SkillReadPaths(scope.ProjectRoot, resourceScope(scope))})
	}
	return out
}

var hexEscape = regexp.MustCompile(`\\x[0-9a-f]{2}`)

// disabledAgents fails open: a corrupt settings file must not block every
// mutation on the machine.
func disabledAgents(log output.Log) []model.AgentType {
	disabled, _, err := settings.ReadDisabled()
	if err != nil {
		// Rust's {:?} writes a byte that is not UTF-8 as \xE9, %q as \xe9.
		dir := hexEscape.ReplaceAllStringFunc(fmt.Sprintf("%q", paths.AppDataDir()),
			func(m string) string { return `\x` + strings.ToUpper(m[2:]) })
		log.Warnf("ignoring unreadable agent settings in %s: %v", dir, err)
	}
	return disabled
}

// readersOf lists who reads safe now, so it is asked before anything moves. A
// directory counts only with a root manifest; a definitely dangling link counts
// too, being a stranded Referrer.
func readersOf(all []agentDirs, safe string) []model.AgentType {
	var out []model.AgentType
	for _, agent := range all {
		if slices.ContainsFunc(agent.read, func(dir string) bool {
			entry := paths.Join(dir, safe)
			if rootMarker(entry) == markerPresent {
				return true
			}
			if !isLink(entry) {
				return false
			}
			_, err := os.Stat(entry)
			return errors.Is(err, fs.ErrNotExist)
		}) {
			out = append(out, agent.id)
		}
	}
	return out
}

// findsNothing: no Master and every slot empty.
func (p repairPlan) findsNothing() bool {
	return !p.masterExists && !slices.ContainsFunc(p.rows, func(r plannedReferrer) bool { return r.shape != ShapeAbsent })
}

// adopts is the directory this plan makes the Master, "" for none.
func (p repairPlan) adopts() string {
	for _, r := range p.rows {
		if r.action == actAdopt {
			return r.path
		}
	}
	return ""
}

// pathKey folds the spellings Rust's PathBuf equality does.
func pathKey(path string) string {
	var b strings.Builder
	for _, c := range components(path) {
		b.WriteString(c.name)
		b.WriteByte(0)
	}
	return b.String()
}

// planRepair plans one skill. inLock decides adoption (only content aghub
// installed may move); grantTo is who reads it today and is owed a Referrer.
func planRepair(scope model.WriteScope, name string, inLock bool, grantTo []model.AgentType, log output.Log) repairPlan {
	safe := sanitize.Name(name)
	plan := repairPlan{name: name, safe: safe, master: paths.Join(MasterStoreDir(scope), safe), scope: scope}
	base := scope.ProjectRoot
	if base == "" {
		base = paths.Home()
	}
	sharedSlot := paths.Join(paths.Join(base, ".agents/skills"), safe)
	all := roster(scope)

	// Candidates come from write dirs, not from what is on disk, so that a
	// missing or broken Referrer is reported. One row per path.
	index := map[string]int{}
	for _, agent := range all {
		if agent.write == "" {
			continue
		}
		path := paths.Join(agent.write, safe)
		i, ok := index[pathKey(path)]
		if !ok {
			i = len(plan.rows)
			index[pathKey(path)] = i
			plan.rows = append(plan.rows, plannedReferrer{path: path, shared: samePath(path, sharedSlot)})
		}
		plan.rows[i].agents = append(plan.rows[i].agents, agent.id)
	}
	plan.masterExists = entryExists(plan.master)
	for i := range plan.rows {
		plan.rows[i].shape, plan.rows[i].via = ClassifyShape(plan.rows[i].path, plan.master)
	}

	// A slot only disabled agents use is not aghub's to touch.
	disabled := disabledAgents(log)
	managed := func(ids []model.AgentType) bool {
		return slices.ContainsFunc(ids, func(a model.AgentType) bool { return !slices.Contains(disabled, a) })
	}
	// Whether a Referrer is owed depends on whether a Master will exist, and in
	// a migration it is only about to be adopted out of the shared slot.
	willHaveMaster := plan.masterExists || slices.ContainsFunc(plan.rows, func(r plannedReferrer) bool {
		return r.shared && inLock && r.shape == ShapeUnmigratedCopy && managed(r.agents)
	})
	for i := range plan.rows {
		if row := &plan.rows[i]; managed(row.agents) {
			planAction(row, inLock, willHaveMaster, grantTo)
		}
	}
	// Referrers to nothing are never written.
	if !willHaveMaster {
		for i := range plan.rows {
			if row := &plan.rows[i]; row.action == actCreate || row.action == actRelink {
				row.action, row.refuse = actRefuse, refuseMasterMissing
			}
		}
	}

	refuseTrackedSources(plan.rows)

	// Stale links in dirs an agent only reads keep it reading the skill there,
	// so "remove for this agent alone" would refuse forever. Four guards decide
	// a detach: three in unlinkPermitted, and unlinkAuthorized.
	adopt := plan.adopts()
	covered := map[model.AgentType]bool{}
	for _, agent := range all {
		if agent.write == "" || slices.Contains(disabled, agent.id) {
			continue
		}
		slot := paths.Join(agent.write, safe)
		if i, ok := index[pathKey(slot)]; ok {
			switch row := plan.rows[i]; row.action {
			case actCreate, actRelink, actAdopt:
				covered[agent.id] = true
			case actLeave:
				covered[agent.id] = row.shape == ShapeConformant
			}
		}
	}
	var unlinks []plannedReferrer
	for _, agent := range all {
		// The fallible probe runs even for an uncovered agent: it is the only
		// thing that notices an unreadable compat dir.
		for _, dir := range compatDirs(agent.write, agent.read) {
			entry := paths.Join(dir, safe)
			permitted, err := unlinkPermitted(entry, plan.master, adopt, plan.rows)
			row := plannedReferrer{agents: []model.AgentType{agent.id}, path: entry, action: actUnlink}
			switch {
			case err != nil:
				row.action, row.refuse = actRefuse, refuseUnreadableCompat
				row.shape, row.via = ClassifyShape(entry, plan.master)
				unlinks = append(unlinks, row)
				continue
			case !permitted || !unlinkAuthorized(entry, safe, all, covered):
				continue
			}
			// One compat dir, however spelled, is one row.
			identity := entryIdentity(entry)
			if !slices.ContainsFunc(unlinks, func(r plannedReferrer) bool { return samePath(entryIdentity(r.path), identity) }) {
				row.shape, row.via = ClassifyShape(entry, plan.master)
				unlinks = append(unlinks, row)
			}
		}
	}
	plan.rows = append(plan.rows, unlinks...)

	rank := func(r plannedReferrer) int {
		switch {
		case r.action == actAdopt:
			return 0
		case r.action == actUnlink:
			return 3
		case r.shared:
			return 2
		}
		return 1
	}
	slices.SortStableFunc(plan.rows, func(a, b plannedReferrer) int { return rank(a) - rank(b) })
	return plan
}

func planAction(row *plannedReferrer, inLock, masterExists bool, grantTo []model.AgentType) {
	refuse := func(kind refuseKind) { row.action, row.refuse = actRefuse, kind }
	switch row.shape {
	case ShapeAbsent:
		// Repair hands a skill to nobody who could not read it already.
		if masterExists && slices.ContainsFunc(row.agents, func(a model.AgentType) bool { return slices.Contains(grantTo, a) }) {
			row.action = actCreate
		}
	case ShapeUnmigratedCopy:
		// Only the shared slot of a lock-named skill may become the Master.
		if row.shared && inLock {
			row.action = actAdopt
		} else {
			row.action = actLeaveForeign
		}
	case ShapeForeignDir:
		row.action = actLeaveForeign
	case ShapeAliasedMaster:
		refuse(refuseAliasedMaster)
	case ShapeMasterIsLink:
		refuse(refuseMasterIsLink)
	case ShapeMasterIsNotADir:
		refuse(refuseMasterIsNotADir)
	case ShapeReferrerIsNotADir:
		refuse(refuseReferrerIsNotADir)
	case ShapeForkedCopy:
		row.action = actQuarantine
	case ShapeChain, ShapeForeignTarget, ShapeDangling:
		row.action = actRelink
	}
}

// refuseTrackedSources refuses to move a real directory git tracks: it is
// authored in place, and moving it takes it out of version control.
func refuseTrackedSources(rows []plannedReferrer) {
	var tracked []string
	var undecided []int
	var trackedRows []int
	for i, row := range rows {
		if row.action != actAdopt && row.action != actQuarantine {
			continue
		}
		switch gitTracked(row.path) {
		case gitYes:
			tracked = append(tracked, row.path)
			trackedRows = append(trackedRows, i)
		case gitUndecided:
			undecided = append(undecided, i)
		}
	}
	for _, i := range trackedRows {
		rows[i].action, rows[i].refuse, rows[i].tracked = actRefuse, refuseGitTracked, tracked
	}
	for _, i := range undecided {
		rows[i].action, rows[i].refuse = actRefuse, refuseGitUndecided
	}
}

type gitAnswer int

const (
	gitNo gitAnswer = iota
	gitYes
	gitUndecided
)

var gitProbeTimeout = 10 * time.Second

// gitTracked reads only git's exit code: 0 tracked, 1 not; anything else, a
// missing git or a hang is undecided when a repository is right there.
func gitTracked(path string) gitAnswer {
	parent, _ := splitLeaf(path)
	// No .git above: decided without git, so that a machine without it can
	// still repair.
	inRepo := false
	for dir := parent; dir != "" && !inRepo; {
		inRepo = paths.Exists(paths.Join(dir, ".git"))
		up, _ := splitLeaf(dir)
		if up == dir {
			break
		}
		dir = up
	}
	if !inRepo {
		return gitNo
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", trimSeparators(parent), "ls-files", "--error-unmatch", "--", path)
	cmd.WaitDelay = time.Second // a grandchild may hold the pipes open
	// git hooks set these; inherited, they make git answer for another repository.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		key, _, _ := strings.Cut(v, "=")
		switch strings.ToUpper(key) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_NAMESPACE":
			return true
		}
		return false
	})
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return gitYes
	case errors.As(err, &exit) && exit.ExitCode() == 1 && ctx.Err() == nil:
		return gitNo
	}
	return gitUndecided
}

// isLinkChecked is isLink failing closed: only a definite absence is false.
func isLinkChecked(path string) (bool, error) {
	if _, err := os.Lstat(path); err != nil {
		if absent(err) {
			return false, nil
		}
		return false, err
	}
	return isLink(path), nil
}

// unlinkPermitted is the three guards asked of the disk, when planning and
// again right before the unlink: the entry is no planned row's own path (what
// this run writes), it is a link, and it reaches this Master or the directory
// this run adopts as one.
func unlinkPermitted(entry, master, adopt string, rows []plannedReferrer) (bool, error) {
	identity := entryIdentity(entry)
	if slices.ContainsFunc(rows, func(r plannedReferrer) bool {
		return r.action != actUnlink && samePath(entryIdentity(r.path), identity)
	}) {
		return false, nil
	}
	linked, err := isLinkChecked(entry)
	if err != nil || !linked {
		return false, err
	}
	return sameObject(entry, master) || adopt != "" && sameObject(entry, adopt), nil
}

// unlinkAuthorized is the fourth guard: every agent reading entry is served by
// its own write slot afterwards, and somebody does read it.
func unlinkAuthorized(entry, leaf string, all []agentDirs, covered map[model.AgentType]bool) bool {
	identity := entryIdentity(entry)
	observed := false
	for _, agent := range all {
		if !slices.ContainsFunc(agent.read, func(dir string) bool {
			return samePath(entryIdentity(paths.Join(dir, leaf)), identity)
		}) {
			continue
		}
		observed = true
		if agent.write == "" || !covered[agent.id] {
			return false
		}
	}
	return observed
}
