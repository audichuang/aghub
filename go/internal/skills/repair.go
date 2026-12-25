package skills

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/audichuang/aghub/go/internal/atomicfile"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// The execution half of `repair`. A process dying at any point leaves the old
// real directory still serving the skill, or the Master with that directory
// still in place, so there is no rollback: a re-run finishes the job. The one
// destructive step, swapping the shared slot, goes last and only ever moves a
// directory aside.

// The outcomes: what repair did, not what the skill is.
const (
	Conformant = "conformant" // nothing written
	Migrated   = "migrated"   // a Master was adopted
	Relinked   = "relinked"   // Referrers created or repointed
	Reconciled = "reconciled" // an identical fork was quarantined
	Tidied     = "tidied"     // only stale links were detached
	Refused    = "refused"    // a decision the next run repeats
	Failed     = "failed"     // an error; a re-run may clear it
)

// Outcome is one of the outcomes above; Refused and Failed say why and what to
// do next.
type Outcome struct {
	Kind, Reason, Fix string
}

// MarshalJSON writes a bare string, or {"refused": {"reason", "fix"}}.
func (o Outcome) MarshalJSON() ([]byte, error) {
	if o.Kind != Refused && o.Kind != Failed {
		return output.Marshal(o.Kind)
	}
	return output.Marshal(map[string]any{o.Kind: struct {
		Reason string `json:"reason"`
		Fix    string `json:"fix"`
	}{o.Reason, o.Fix}})
}

// RepairReport is the result of one skill's repair.
type RepairReport struct {
	Name    string  `json:"name"`
	Shape   any     `json:"shape"` // the shape found, nil when repair failed
	Outcome Outcome `json:"outcome"`
	Master  string  `json:"master"`
	// Referrers were created or repointed, Unlinked detached.
	Referrers   []string `json:"referrers"`
	Unlinked    []string `json:"unlinked"`
	Quarantined *string  `json:"quarantined"`
	// Fused are the agents that still share one directory.
	Fused  []model.AgentType `json:"fused"`
	DryRun bool              `json:"dry_run"`
}

func newReport(name, master string, dryRun bool) RepairReport {
	return RepairReport{Name: name, Master: master, Outcome: Outcome{Kind: Conformant},
		Referrers: []string{}, Unlinked: []string{}, Fused: []model.AgentType{}, DryRun: dryRun}
}

var shapeNames = map[Shape]string{
	ShapeConformant: "conformant", ShapeAbsent: "absent", ShapeUnmigratedCopy: "unmigrated_copy",
	ShapeForeignDir: "foreign_dir", ShapeAliasedMaster: "aliased_master",
	ShapeChain: "chain", ShapeForeignTarget: "foreign_target", ShapeDangling: "dangling",
	ShapeForkedCopy: "forked_copy", ShapeMasterIsLink: "master_is_link",
	ShapeMasterIsNotADir: "master_is_not_a_dir", ShapeReferrerIsNotADir: "referrer_is_not_a_dir",
}

func shapeValue(shape Shape, via string) any {
	switch {
	case shape == ShapeChain:
		return map[string]any{"violation": map[string]any{"chain": map[string]string{"via": via}}}
	case shape > ShapeChain:
		return map[string]string{"violation": shapeNames[shape]}
	}
	return shapeNames[shape]
}

// repairError is an I/O error with what was being done, its code kept.
func repairError(context string, err error) error {
	coded := ioFailure(err).(*model.Error)
	coded.Message = "IO error: " + context + ": " + strings.TrimPrefix(coded.Message, "IO error: ")
	return coded
}

// Repair repairs name, or with nil every skill the scope's lock names. A failing
// skill becomes a Failed row, so the answer is always a complete receipt.
func (m Mutation) Repair(name *string, dryRun bool) ([]RepairReport, error) {
	// One lock for the batch, taken before the lock file is read: that read
	// decides which directory may be adopted as a Master. A preview takes none.
	if !dryRun {
		scope := lock.Global
		if m.Scope.ProjectRoot != "" {
			scope = lock.Project(m.Scope.ProjectRoot)
		}
		held, err := lock.Acquire("skill repair (bulk)", scope)
		if err != nil {
			return nil, repairError("acquire the mutation lock", err)
		}
		defer held.Release()
	}
	inLock := map[string]bool{}
	if root := m.Scope.ProjectRoot; root == "" {
		file, err := lock.ReadGlobalChecked()
		if err != nil {
			return nil, repairError("read the global skill lock", err)
		}
		for n := range file.Skills {
			inLock[n] = true
		}
	} else {
		file, err := lock.ReadLocalChecked(root)
		if err != nil {
			return nil, repairError("read the project skill lock", err)
		}
		for n := range file.Skills {
			inLock[n] = true
		}
	}
	// A named skill is repaired even when unlocked: the lock only decides
	// adoption.
	var work []string
	if name != nil {
		work = []string{*name}
	} else {
		for n := range inLock {
			work = append(work, n)
		}
		slices.Sort(work)
	}
	reports := []RepairReport{}
	for _, n := range work {
		report, err := m.repairOne(n, inLock[n], dryRun)
		switch {
		case err != nil:
			// No path: that would claim a write landed.
			report = newReport(n, "", dryRun)
			report.Outcome = Outcome{Failed, err.Error(), fmt.Sprintf("fix the cause above (most often a permission on the skill "+
				"directory), then re-run `aghub-cli repair %s` — repair is idempotent, so a partly-applied skill "+
				"is picked up where it stands", n)}
		case report.Outcome.Kind == Conformant && name == nil:
			continue // a batch stays quiet about healthy skills
		}
		reports = append(reports, report)
	}
	return reports, nil
}

func (m Mutation) repairOne(name string, inLock, dryRun bool) (RepairReport, error) {
	if MasterStoreDir(m.Scope) == "" {
		return RepairReport{}, model.InvalidConfig("Cannot resolve the .aghub Master store directory")
	}
	// Asked against the layout as it stands, under the same lock as the plan.
	grantTo := readersOf(roster(m.Scope), sanitize.Name(name))
	plan := planRepair(m.Scope, name, inLock, grantTo, m.Log)
	// A typo. A locked name with nothing on disk stays conformant.
	if !inLock && len(grantTo) == 0 && plan.findsNothing() {
		report := newReport(name, plan.master, dryRun)
		if len(plan.rows) > 0 {
			report.Shape = shapeValue(plan.rows[0].shape, plan.rows[0].via)
		}
		report.Outcome = Outcome{Refused,
			fmt.Sprintf("no skill named '%s' at this scope: no Master at %s, no lock entry, and no agent reads it from "+
				"any of its skill dirs", name, paths.Native(plan.master)),
			"check the spelling: repair takes the SKILL.md frontmatter `name:`. List what exists with " +
				"`aghub-cli doctor` (or `get skills -a all`); to install it, use " +
				"`aghub-cli source sync <source> --skill <name> --install-missing`"}
		return report, nil
	}
	return m.executeRepair(plan, dryRun)
}

// executeRepair applies plan. A dry run takes the same branches and writes
// nothing.
func (m Mutation) executeRepair(plan repairPlan, dryRun bool) (RepairReport, error) {
	report := newReport(plan.name, plan.master, dryRun)
	// The shared slot where there is one: every broken shape shows up there.
	if len(plan.rows) > 0 {
		shown := plan.rows[0]
		if i := slices.IndexFunc(plan.rows, func(r plannedReferrer) bool { return r.shared }); i >= 0 {
			shown = plan.rows[i]
		}
		report.Shape = shapeValue(shown.shape, shown.via)
	}
	disabled := disabledAgents(m.Log)
	for _, row := range plan.rows {
		if !row.shared {
			continue
		}
		for _, agent := range row.agents {
			if !slices.Contains(disabled, agent) {
				report.Fused = append(report.Fused, agent)
			}
		}
	}

	// A refusal blocks the whole plan: half a repair is how a skill ends up
	// readable from nowhere.
	for _, row := range plan.rows {
		if row.action == actRefuse {
			reason, fix := refusalText(row, plan.name)
			report.Outcome = Outcome{Refused, reason, fix}
			return report, nil
		}
	}
	// Every fork is compared before anything is written. Two hashing errors are
	// not evidence of sameness.
	for _, row := range plan.rows {
		if row.action != actQuarantine {
			continue
		}
		fork, forkErr := skill.FolderHash(row.path)
		master, masterErr := skill.FolderHash(plan.master)
		switch err := cmp.Or(forkErr, masterErr); {
		case err != nil:
			report.Outcome = Outcome{Refused,
				fmt.Sprintf("cannot hash %s to compare it with the master: %s", paths.Native(row.path), err),
				fmt.Sprintf("make it readable, or move it aside yourself (`mv %s %s.bak`) and re-run `aghub-cli repair %s`",
					paths.Native(row.path), paths.Native(row.path), plan.name)}
			return report, nil
		case fork != master:
			report.Outcome = Outcome{Refused,
				fmt.Sprintf("%s holds content that differs from the master at %s", paths.Native(row.path), paths.Native(plan.master)),
				fmt.Sprintf("both copies are preserved; aghub will not choose which one to discard. Compare them first: "+
					"`diff -r %s %s`. If you choose to consolidate them, move the copy you do not want aside and re-run "+
					"`aghub-cli repair %s`", paths.Native(row.path), paths.Native(plan.master), plan.name)}
			return report, nil
		}
	}

	// The Master first, copied and never renamed.
	adopt := plan.adopts()
	if adopt != "" {
		report.Outcome.Kind = Migrated
		// Only what this call created is cleaned up: a Master that was there
		// may be the only intact copy.
		if !dryRun && !paths.Exists(plan.master) {
			if err := ensureStoreParent(plan.master); err != nil {
				return report, repairError("create master store", err)
			}
			// A partial Master would read as a diverged fork forever.
			if err := stageMaster(plan.master, func(stage string) error {
				return copyPreservingLinks(adopt, stage, plan.master)
			}); err != nil {
				return report, repairError("copy master out of the shared slot", err)
			}
		}
	}

	// Private Referrers next: additive.
	for _, row := range plan.rows {
		if row.action != actCreate && row.action != actRelink {
			continue
		}
		if report.Outcome.Kind == Conformant {
			report.Outcome.Kind = Relinked
		}
		report.Referrers = append(report.Referrers, row.path)
		if dryRun {
			continue
		}
		// A link left there is only ever unlinked, never recursed into.
		if isLink(row.path) {
			if err := Unlink(row.path); err != nil {
				return report, repairError("unlink stale referrer", err)
			}
		}
		if err := paths.MkdirAll(paths.Parent(row.path)); err != nil {
			return report, repairError("create referrer dir", err)
		}
		if err := symlink(plan.master, row.path); err != nil {
			return report, repairError("create referrer", err)
		}
	}

	// The shared slot (or an identical fork elsewhere): the destructive step.
	for _, row := range plan.rows {
		if row.action != actQuarantine && (adopt == "" || !paths.Same(row.path, adopt)) {
			continue
		}
		if row.action == actQuarantine && report.Outcome.Kind == Conformant {
			report.Outcome.Kind = Reconciled
		}
		dest := quarantineDir(plan)
		report.Quarantined = &dest
		report.Referrers = append(report.Referrers, row.path)
		if dryRun {
			continue
		}
		if err := swapSlot(row.path, plan.master, dest); err != nil {
			return report, err
		}
	}

	// Detaches last: until the write slot is on disk, the stale link is the
	// agent's only way in.
	for _, row := range plan.rows {
		if row.action != actUnlink {
			continue
		}
		if !dryRun {
			removed, err := m.detach(plan, row.path, adopt)
			if err != nil {
				return report, err
			}
			if !removed {
				continue
			}
		}
		if report.Outcome.Kind == Conformant {
			report.Outcome.Kind = Tidied
		}
		report.Unlinked = append(report.Unlinked, row.path)
	}
	return report, nil
}

// detach unlinks a stale compat Referrer after asking all four guards again:
// npx or the user may have changed the disk since the plan.
func (m Mutation) detach(plan repairPlan, entry, adopt string) (bool, error) {
	permitted, err := unlinkPermitted(entry, plan.master, adopt, plan.rows)
	if err != nil {
		return false, repairError("recheck compat referrer before unlink", err)
	}
	if !permitted {
		return false, nil
	}
	all := roster(plan.scope)
	disabled := disabledAgents(m.Log)
	covered := map[model.AgentType]bool{}
	for _, agent := range all {
		if agent.write != "" && !slices.Contains(disabled, agent.id) {
			shape, _ := ClassifyShape(paths.Join(agent.write, plan.safe), plan.master)
			covered[agent.id] = shape == ShapeConformant
		}
	}
	if !unlinkAuthorized(entry, plan.safe, all, covered) {
		return false, nil
	}
	// Report only what this call removed.
	if _, err := os.Lstat(entry); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err := Unlink(entry); err != nil {
		return false, repairError("unlink stale compat referrer", err)
	}
	return true, nil
}

// quarantineDir is <store>/.quarantine/<name>/<stamp>. Nested, since names hold
// hyphens; the sanitized name is one plain component.
func quarantineDir(plan repairPlan) string {
	now := time.Now()
	return paths.Join(paths.Join(paths.Join(paths.Parent(plan.master), ".quarantine"), plan.safe),
		fmt.Sprintf("%d-%09d", now.Unix(), now.Nanosecond()))
}

// swapSlot replaces the directory at slot by a link to master, keeping it at
// dest. The link is made first, under a dot name no scanner reads: it proves
// linking works here before anything moves.
func swapSlot(slot, master, dest string) error {
	parent, name := paths.Parent(slot), paths.FileName(slot)
	temp := paths.Join(parent, "."+name+".aghub-migrating")
	if err := Unlink(temp); err != nil {
		return repairError("clear stale temp link", err)
	}
	if err := symlink(master, temp); err != nil {
		return repairError("create temp referrer link", err)
	}
	// Reusing a stamp would merge two forks into one.
	if paths.Exists(dest) {
		return model.InvalidConfig("quarantine " + paths.Native(dest) + " already exists; refusing to merge two forks")
	}
	if err := paths.MkdirAll(paths.Parent(dest)); err != nil {
		return repairError("create quarantine dir", err)
	}
	if err := os.Rename(slot, dest); err != nil {
		// No copy-and-delete fallback: it can half copy.
		_ = Unlink(temp)
		return repairError("move the fork into quarantine", err)
	}
	// Only now: a link cannot be renamed over a non-empty directory.
	if err := os.Rename(temp, slot); err != nil {
		_ = Unlink(temp)
		return repairError("move the referrer link into place", err)
	}
	return nil
}

// symlink makes link point at target, which is stored as given.
func symlink(target, link string) error {
	absolute := resolved(target, link)
	if !paths.IsDir(absolute) {
		return os.Symlink(target, link)
	}
	return createLink(target, absolute, link)
}

// resolved is where a link at link that stores target leads.
func resolved(target, link string) string {
	if filepath.IsAbs(target) {
		return target
	}
	return paths.Join(paths.Parent(link), target)
}

// copyPreservingLinks copies everything under src, links re-made as links, into
// dst, which is to be renamed to final: a junction stores an absolute target.
// Unlike copyTree it applies no exclusions: this moves a skill, not installs one.
func copyPreservingLinks(src, dst, final string) error {
	if err := paths.MkdirAll(dst); err != nil {
		return err
	}
	entries, err := paths.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		from, to := paths.Join(src, entry.Name()), paths.Join(dst, entry.Name())
		switch {
		case isLink(from):
			var target string
			if target, err = os.Readlink(from); err != nil {
				break
			}
			if paths.IsDir(from) {
				err = createLink(target, resolved(target, paths.Join(final, entry.Name())), to)
			} else {
				err = os.Symlink(target, to)
			}
		case entry.IsDir():
			err = copyPreservingLinks(from, to, paths.Join(final, entry.Name()))
		default:
			err = atomicfile.Copy(from, to)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func refusalText(row plannedReferrer, name string) (reason, fix string) {
	at := paths.Native(row.path)
	replace := fmt.Sprintf("replace the store entry with a real directory, then re-run `aghub-cli repair %s`", name)
	switch row.refuse {
	case refuseAliasedMaster:
		return at + " IS the master, reached through a symlinked parent",
			fmt.Sprintf("a parent of %s is a symlink; resolve that symlink (or move the store) so the master and the "+
				"referrer are distinct paths", at)
	case refuseMasterIsLink:
		return "the store holds a link where it must hold a real directory", replace
	case refuseMasterIsNotADir:
		return "something that is not a directory occupies the master path", replace
	case refuseReferrerIsNotADir:
		return at + " is neither a link nor a directory",
			fmt.Sprintf("move %s aside yourself, then re-run `aghub-cli repair %s`", at, name)
	case refuseMasterMissing:
		return "there is no master and nothing that may be adopted as one",
			fmt.Sprintf("nothing to repair from — install it again with `aghub-cli source sync <owner/repo> -a <agent>` "+
				"(or `aghub-cli -a <agent> add skill --from <dir>`), or delete the dead referrer at %s", at)
	case refuseUnreadableCompat:
		return at + " could not be read, so it is undecided whether it is safe to detach",
			fmt.Sprintf("fix the permission on %s (or one of its parent directories), or move it aside if it is not yours "+
				"to change or its mount is unreachable — repair proceeds once the path is readable or gone; then re-run "+
				"`aghub-cli repair %s`", at, name)
	case refuseGitTracked:
		return fmt.Sprintf("git tracks %s, so it is authored in place rather than installed — migrating would move it "+
				"into the store and delete it from version control", paths.Native(strings.Join(row.tracked, ", "))),
			fmt.Sprintf("keep authoring it there, or migrate it deliberately: `git rm -r --cached %s` (and commit that), "+
				"then re-run `aghub-cli repair %s`", paths.Native(strings.Join(row.tracked, " ")), name)
	}
	return at + " is inside a git repository, but `git` could not say whether it tracks the directory",
		fmt.Sprintf("make `git ls-files --error-unmatch %s` answer — install `git`, or repair the repository above it "+
			"— then re-run `aghub-cli repair %s`", at, name)
}
