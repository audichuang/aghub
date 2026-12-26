package update

import (
	"errors"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skills"
)

// commitTree is a source at a commit some lock entry records.
type commitTree struct {
	repo   *Repository
	pinned *Pinned // nil when it could not be had
}

// recorded is the folder of the locked skill name as its source held it at the
// recorded commit, "" when it cannot be had. Skills of one commit share one
// fetch, and f.Remove deletes all of it. It goes to the network: hold no lock.
func (d Deps) recorded(f *Fetched, name string, scope model.WriteScope) string {
	e, ok := lockEntries(scope)[name]
	if !ok || e.RefCommit == nil || !git.ClassifyRef(e.RefCommit).Pinned || e.SkillPath == nil || fixtureRoot() != "" ||
		hostIsGuessed(e.Source, &e.SourceURL, e.SourceType) {
		return ""
	}
	folder, ok := folderOf(*e.SkillPath)
	if !ok {
		return ""
	}
	sr := sourceRef(entryCloneSource(e.Source, &e.SourceURL, e.SourceType), e.RefCommit)
	at := f.commits[sr]
	if at == nil {
		at = &commitTree{}
		if f.commits == nil {
			f.commits = map[SourceRef]*commitTree{}
		}
		f.commits[sr] = at
		if d.unavailable(sr.Source) {
			return ""
		}
		at.repo = d.NewRepository()
		// Its failure is no news to the user: the update itself got through.
		at.repo.Observe = nil
		if shallow, ok := at.repo.Git.(*git.GitShallow); ok {
			shallow.ByCommit = true
		}
		at.repo.Until(d.until(FetchTimeout))
		pinned, err := at.repo.Resolve(sr, d.Token(sr.Source))
		if err != nil {
			d.Log.Debugf("skill '%s': the recorded commit cannot be fetched: %s", name, git.RedactSourceCredentials(err.Error()))
			return ""
		}
		at.pinned = pinned
	}
	if at.pinned == nil {
		return ""
	}
	at.repo.Until(d.until(FetchTimeout))
	tree, err := at.repo.FetchSkills(at.pinned, []Folder{{Path: folder}})
	if err != nil {
		d.Log.Debugf("skill '%s': the recorded commit cannot be read: %s", name, git.RedactSourceCredentials(err.Error()))
		return ""
	}
	f.past = append(f.past, tree)
	file, ok := skillFile(tree.Root, *e.SkillPath)
	if !ok {
		return ""
	}
	return file[:len(file)-len("SKILL.md")-1]
}

// edited is skills.Edited for a report on f, whose folder of name is dir, and
// skills.Uncompared of those that are.
func (d Deps) edited(f *Fetched, name string, scope model.WriteScope, dirs []string, dir string) (edited bool, uncompared string) {
	edited, proven := skills.Edited(name, scope, dirs, dir, "")
	if !proven {
		edited, _ = skills.Edited(name, scope, dirs, dir, d.recorded(f, name, scope))
	}
	if edited {
		uncompared = skills.Uncompared(dirs)
	}
	return edited, uncompared
}

// decided runs a write of f that asks first, and again with what the source held
// at the recorded commit if that is what it takes: the fetch is outside its lock.
func (d Deps) decided(f *Fetched, name string, scope model.WriteScope, write func(recorded string, ask bool) error) error {
	if err := git.Stopped(); err != nil {
		return err
	}
	err := write("", true)
	if errors.Is(err, skills.ErrEditUnproven) {
		recorded := d.recorded(f, name, scope)
		if err := git.Stopped(); err != nil {
			return err
		}
		err = write(recorded, false)
	}
	return err
}
