package skills

import (
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/serdeyaml"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// Installed is the outcome of an add. Skill is the skill as it is on disk
// afterwards, not what was requested: a re-add writes nothing.
type Installed struct {
	Skill            model.Skill
	AlreadyInstalled bool
	Materialized
	WroteLock bool
	listed    bool // Skill is as discovery lists it, not a Master just looked at
}

// InstallLocal installs the skill at from (a folder or a SKILL.md) for targets
// and records it in the scope's lock as a local source, rolling its own writes
// back on failure. installName, when set, renames it.
func (m Mutation) InstallLocal(from string, targets []model.AgentType, installName *string) (Installed, error) {
	return m.installLocal(from, targets, installName, CopyLock{inspect: true}, false)
}

// CopyLocal grants target the skill at from within one scope: the recorded
// owner stays as it is, so the lock is neither compared nor written.
func (m Mutation) CopyLocal(from string, target model.AgentType) (Installed, error) {
	return m.installLocal(from, []model.AgentType{target}, nil, CopyLock{NoWrite: true}, true)
}

// CopyLock is what a copy between two scopes does with the destination's lock.
// The zero value records the copied folder as a local source.
type CopyLock struct {
	Source               *skill.LockSource // the source scope's owner
	SkillPath, RefCommit *string
	Hash                 string // the stored hash that goes with Source
	UpstreamName         string // the source's name, for a skill renamed here
	Installed            string // Hash's InstalledHash
	// NoWrite leaves the copy untracked. A destination entry naming another
	// owner still refuses it.
	NoWrite bool
	// Refusal is why the destination cannot take Source.
	Refusal error

	inspect bool // from is not a skill aghub already holds
}

// CopyAcross grants target the skill at from, which another scope holds.
func (m Mutation) CopyAcross(from string, target model.AgentType, record CopyLock) (Installed, error) {
	return m.installLocal(from, []model.AgentType{target}, nil, record, false)
}

// LockScopes takes the mutation locks of several scopes at once, in the order
// that cannot deadlock.
func LockScopes(op string, scopes ...model.WriteScope) (release func(), err error) {
	var all []lock.Scope
	for _, s := range scopes {
		all = append(all, lock.For(s.ProjectRoot))
	}
	held, err := lock.Acquire(op, all...)
	if err != nil {
		return nil, ioFailure(err)
	}
	return held.Release, nil
}

func (m Mutation) installLocal(from string, targets []model.AgentType, installName *string, record CopyLock, keepOwner bool) (Installed, error) {
	var none Installed
	// A target whose config exists but does not parse refuses the install.
	for _, agent := range targets {
		if _, err := m.Load(agent); err != nil {
			return none, err
		}
	}
	expanded := paths.Expand(from)
	parsed, err := skill.Parse(expanded)
	if err != nil {
		return none, model.InvalidConfig("Failed to parse skill: " + err.Error())
	}
	name := parsed.Name
	if installName != nil {
		name = *installName
	}
	safe := sanitize.Name(name)
	sourceRoot := skillSourceRoot(expanded)

	held, err := m.guard("install local skill")
	if err != nil {
		return none, err
	}
	defer held.Release()

	if record.Refusal != nil {
		return none, record.Refusal
	}
	checked := ""
	if record.inspect {
		checked = contentHash(sourceRoot)
		if m, err = m.forContent(name, sourceRoot); err != nil {
			return none, err
		}
		if want, ok := m.Judged[name]; ok {
			checked = want
		}
	}

	shown := strings.ToValidUTF8(expanded, "\uFFFD")
	source := skill.LockSource{Source: shown, SourceType: "local", SourceURL: shown}
	if record.Source != nil {
		source = *record.Source
	}
	store := MasterStoreDir(m.Scope)
	master := ""
	if store != "" {
		master = paths.Join(store, safe)
	}
	allLinked := func(agents []model.AgentType) bool {
		return master != "" && len(agents) > 0 && !slices.ContainsFunc(agents, func(a model.AgentType) bool {
			return !linkedTo(a, m.Scope, safe, master)
		})
	}
	renamed := name != parsed.Name
	// The folder is the user's, who can write it between the check and the copy.
	var changed error
	original := sourceRoot
	fill := func(stage string) error {
		if err := copyTree(original, stage); err != nil {
			return err
		}
		if record.inspect && contentHash(stage) != checked {
			changed = contentChanged(name)
			return changed
		}
		if renamed {
			return rewriteMasterName(stage, name)
		}
		return nil
	}
	// What a run killed before its lock write left is taken over, not "taken".
	resumed := false
	untracked := func() bool { _, tracked := LockOwner(name, m.Scope); return !tracked }
	if renamed && master != "" && paths.IsDir(master) && untracked() {
		temp, err := os.MkdirTemp("", "aghub-rename-")
		if err != nil {
			return none, ioFailure(err)
		}
		defer paths.RemoveDirAll(temp)
		if err := fill(temp); changed != nil {
			return none, changed
		} else if err != nil {
			return none, ioFailure(err)
		}
		want, wantErr := skill.ComparisonHash(temp)
		have, haveErr := skill.ComparisonHash(master)
		if resumed = wantErr == nil && haveErr == nil && want == have; resumed {
			sourceRoot = temp
		}
	}
	// A name the agent already sees, in any folder, is taken. Only a slot that
	// already links to this Master makes a re-add a no-op.
	for _, agent := range targets {
		current, err := m.Load(agent)
		if err != nil {
			return none, err
		}
		if slices.ContainsFunc(current, func(s model.Skill) bool { return s.Name == name }) &&
			(installName != nil && !resumed || !allLinked([]model.AgentType{agent})) {
			return none, model.ResourceExists("skill", name)
		}
	}

	adopts, err := Adoption{Name: name, SourceRoot: sourceRoot, Scope: m.Scope, Source: source,
		AlreadyInstalled: allLinked(targets), KeepOwner: keepOwner}.Guard()
	if err != nil {
		return none, err
	}
	if master == "" {
		return none, model.ValidationFailed("Master for skill '" + name + "' could not be resolved")
	}
	exists := paths.Exists(master)
	if exists && installName != nil && renamed && !resumed {
		return none, model.ResourceExists("skill", name)
	}
	if !record.NoWrite && (!exists || adopts) {
		// Before any write: an unreadable lock must not leave an untracked skill.
		if err := lock.EnsureWritable(m.Scope.ProjectRoot == "", m.Scope.ProjectRoot); err != nil {
			return none, ioFailure(err)
		}
	}

	if record.inspect && !exists {
		if err := m.inspect(name, "", sourceRoot); err != nil {
			// Read before the check: a yes must not reach what came after it.
			if refused := (*FindingsError)(nil); errors.As(err, &refused) {
				refused.Judged = map[string]string{name: checked}
			}
			return none, err
		}
	}
	done, err := m.materialize(fill, safe, targets)
	if changed != nil {
		return none, changed
	}
	if err != nil {
		return none, err
	}
	undo := func(removeMaster bool) { Rollback(name, m.Scope, done.CreatedDirs, removeMaster) }
	for _, result := range done.Results {
		if err := singleAgentInstalled([]AgentResult{result}, name); err != nil {
			undo(done.CreatedMaster)
			return none, err
		}
	}
	// Parsed before the lock write, so a bad Master leaves no ghost entry.
	installed, ok := masterOnDisk(master, name)
	if !ok {
		undo(done.CreatedMaster)
		return none, model.InvalidConfig("the master at '" + paths.Native(master) + "' does not parse")
	}

	covered := slices.ContainsFunc(done.Results, func(r AgentResult) bool { return r.Error == "" })
	wroteLock := !record.NoWrite && (done.CreatedMaster || adopts && covered)
	if wroteLock {
		if err := ensureLinkFree(name, master); err != nil {
			return none, err
		}
		hashed := sourceRoot
		if renamed {
			hashed = master
		}
		hash := record.Hash
		if hash == "" {
			hash, err = skill.FolderHash(hashed)
		}
		switch {
		case err != nil:
		case m.Scope.ProjectRoot == "":
			_, err = skill.WriteGlobalInstallLockHashed(name, source, record.SkillPath, hash, record.RefCommit)
		default:
			_, err = skill.WriteProjectInstallLockHashed(name, source, record.SkillPath, hash, m.Scope.ProjectRoot, record.RefCommit)
		}
		if err == nil && record.UpstreamName != "" {
			err = recordUpstreamName(name, record.UpstreamName, m.Scope)
		}
		if err != nil {
			undo(done.CreatedMaster)
			return none, &model.Error{Code: model.CodeSkillLock, Message: "Failed to update skill lock: " + model.IOMessage(lockCause(err))}
		}
		m.recordInstalledHash(name, hash, record.Installed)
	}

	allInstalled := len(targets) > 0 && !slices.ContainsFunc(done.Results, func(r AgentResult) bool {
		return !r.Installed || r.Error != ""
	})
	return Installed{
		Skill:            installed,
		AlreadyInstalled: !done.CreatedMaster && len(done.CreatedDirs) == 0 && allInstalled,
		Materialized:     done,
		WroteLock:        wroteLock,
	}, nil
}

// lockCause keeps a lock error's own words, which IOMessage would replace with
// the errno under it.
func lockCause(err error) error {
	var own *lock.Error
	if errors.As(err, &own) {
		return errors.New(own.Msg)
	}
	return err
}

// skillSourceRoot is the folder to copy for a skill given as folder or marker.
func skillSourceRoot(path string) string {
	parent, leaf := paths.Parent(path), paths.FileName(path)
	if (leaf == "SKILL.md" || leaf == "skill.md") && !paths.IsDir(path) {
		return parent
	}
	return path
}

// masterOnDisk is the skill as its Master holds it, under the requested name.
func masterOnDisk(master, name string) (model.Skill, bool) {
	parsed, err := skill.Parse(master)
	if err != nil {
		return model.Skill{}, false
	}
	found := convert(parsed, master)
	found.Name = name
	md := strings.ToValidUTF8(paths.Join(master, "SKILL.md"), "\uFFFD")
	found.SourcePath, found.CanonicalPath = &md, &md
	return found, true
}

// rewriteMasterName points the "name" of a Master being made at the name it was
// installed under, keeping every other key and the body.
func rewriteMasterName(master, name string) error {
	md := paths.Join(master, "SKILL.md")
	text, err := paths.ReadFile(md)
	if err != nil {
		return err
	}
	front, body, err := skill.ParseFrontmatter(string(text))
	if err != nil {
		return errors.New("cannot rename the skill: unreadable frontmatter (" + err.Error() + ")")
	}
	front.Values["name"] = serdeyaml.String(name)
	yaml, err := marshalSorted(front.Values)
	if err != nil {
		return err
	}
	return os.WriteFile(md, []byte("---\n"+yaml+"---\n\n"+body+"\n"), 0o666)
}
