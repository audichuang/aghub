package update

import (
	"errors"
	"strings"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skills"
)

// RenameSource is the old entry's coordinates as read before anything was
// fetched.
type RenameSource struct {
	source, sourceType, url string
	ref                     *string
	coordinates             Coordinates
}

// Errors of the fetch half of a rename; refusals are *skills.RenameError.
var (
	ErrCatalogScan = errors.New("Fetched source catalog could not be scanned safely")
	ErrNewNotFound = errors.New("new skill was not found in the fetched source")
)

// PlanRename gives every refusal a rename has without the network, so that a
// preview never passes what the commit refuses.
func PlanRename(old, renamed string, scope model.WriteScope) (*RenameSource, error) {
	if err := skills.DistinctNames(old, renamed); err != nil {
		return nil, err
	}
	refuse := func(message string) (*RenameSource, error) { return nil, &skills.RenameError{Message: message} }
	label := "global"
	if scope.ProjectRoot != "" {
		label = "project"
	}
	var found *lockEntry
	for _, e := range entriesOf(scope) {
		if e.name == old {
			found = &e
			break
		}
	}
	switch {
	case found == nil:
		return refuse("Skill is not in " + label + " lock")
	case found.SkillPath == nil:
		return refuse("Locked skill has no skillPath")
	}
	url, known := knownCloneSource(found.Source, found.SourceURL, found.SourceType)
	if !known {
		return refuse("'" + old + "' records no source URL and its '" + found.SourceType + "' source '" + found.Source +
			"' does not name a host, so aghub cannot tell where to fetch the rename from; re-install it from its real URL first")
	}
	if skills.NameExists(renamed, scope) {
		return nil, skills.TargetExists(renamed)
	}
	return &RenameSource{found.Source, found.SourceType, url, found.Ref, coordinatesOf(*found)}, nil
}

// PreviewRename is PlanRename and the refusals of a skill nobody has, of one the
// user edited, of a new name the source does not have and of the content under it.
// Where the source cannot be had the last two are left out, with a warning, unless
// it has to tell about an edit.
func (d Deps) PreviewRename(m skills.Mutation, old, renamed string, ref *string, scan func() []skills.Holder) error {
	source, err := PlanRename(old, renamed, m.Scope)
	if err != nil {
		return err
	}
	holders := scan()
	if _, err := skills.RenameTargets(old, holders); err != nil {
		return err
	}
	drops, err := m.RenameDrops(old, holders)
	if err != nil {
		return &skills.RenameError{Message: err.Error()}
	}
	edited, proven := false, true
	if !m.OverwriteEdits {
		if edited, proven = skills.Edited(old, m.Scope, drops, "", ""); edited && proven {
			return skills.RenameDropsEdits(old, drops)
		}
	}
	unproven := edited && !proven
	found, err := d.fetchRenamed(source, renamed, ref)
	if err != nil {
		if unproven || errors.Is(err, ErrNewNotFound) || errors.Is(err, ErrCatalogScan) {
			return err
		}
		reason := err.Error()
		if fetch := (*FetchError)(nil); errors.As(err, &fetch) {
			reason = RedactedDetail(fetch)
		}
		m.Log.Warnf("this preview does not cover whether the source has the new name, or its known warning signs: %s", reason)
		return nil
	}
	defer found.tree.Remove()
	if unproven {
		if edited, _ = d.edited(found.tree, old, m.Scope, drops, paths.Parent(found.wanted.SkillFile)); edited {
			return skills.RenameDropsEdits(old, drops)
		}
	}
	return m.PreflightRename(old, found.wanted, holders)
}

// renamedSkill is a skill found by its new name in a fetched source.
type renamedSkill struct {
	tree   *Fetched // the caller removes it
	wanted skills.Fetched
}

// fetchRenamed fetches source at ref, nil for the locked one, and finds renamed
// in it.
func (d Deps) fetchRenamed(source *RenameSource, renamed string, ref *string) (found renamedSkill, err error) {
	if ref == nil {
		ref = source.ref
	}
	d.ByHand.None = true
	tree, err := d.open(sourceRef(source.url, ref), nil, true)
	if err != nil {
		return found, err
	}
	defer func() {
		if err != nil {
			tree.Remove()
		}
	}()
	dirs, err := skill.ScanSkills(tree.Root, skill.ScanOptions{MaxDepth: catalogMaxDepth, FullDepth: true}, nil)
	if err != nil {
		return found, ErrCatalogScan
	}
	for _, dir := range dirs {
		parsed, err := skill.Parse(paths.Join(dir, "SKILL.md"))
		if err != nil || parsed.Name != renamed {
			continue
		}
		relative, ok := strings.CutPrefix(dir, tree.Root)
		if !ok {
			return found, ErrCatalogScan
		}
		folder, err := skill.ParsePath(strings.Trim(strings.ReplaceAll(relative, "\\", "/"), "/"))
		if err != nil {
			return found, ErrCatalogScan
		}
		path := skill.LockSkillFilePath(string(folder))
		file, _ := skillFile(tree.Root, path)
		return renamedSkill{tree, fetchedSkill(file, skill.LockSource{Source: source.source, SourceType: source.sourceType,
			SourceURL: source.url, Ref: ref}, path, tree.Snapshot.CommitOID, &renamed)}, nil
	}
	return found, ErrNewNotFound
}

// Rename fetches the source once, finds the new name in it and runs the
// transaction. ref overrides the locked one for both the fetch and the entry.
func (d Deps) Rename(m skills.Mutation, old, renamed string, ref *string, scan func() []skills.Holder) (hash string, installed []string, err error) {
	skills.Recover(m.Scope)
	source, err := PlanRename(old, renamed, m.Scope)
	if err != nil {
		return "", nil, err
	}
	found, err := d.fetchRenamed(source, renamed, ref)
	if err != nil {
		return "", nil, err
	}
	defer found.tree.Remove()
	err = d.decided(found.tree, old, m.Scope, func(recorded string, ask bool) (err error) {
		hash, installed, err = m.AcceptRename(skills.Rename{
			Old: old, New: renamed, Fetched: found.wanted,
			Unchanged: func() error { return source.coordinates.Unchanged(old, m.Scope) },
			Scan:      scan,
			Recorded:  recorded, Ask: ask,
		})
		return err
	})
	return hash, installed, err
}

// RedactedDetail is a fetch failure's detail without credentials.
func RedactedDetail(e *FetchError) string { return git.RedactSourceCredentials(e.Detail) }
