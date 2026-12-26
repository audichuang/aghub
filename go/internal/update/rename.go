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
	case found.path == nil:
		return refuse("Locked skill has no skillPath")
	}
	url, known := knownCloneSource(found.source, found.sourceURL, found.sourceType)
	if !known {
		return refuse("'" + old + "' records no source URL and its '" + found.sourceType + "' source '" + found.source +
			"' does not name a host, so aghub cannot tell where to fetch the rename from; re-install it from its real URL first")
	}
	if skills.NameExists(renamed, scope) {
		return nil, skills.TargetExists(renamed)
	}
	return &RenameSource{found.source, found.sourceType, url, found.ref, coordinatesOf(*found)}, nil
}

// Rename fetches the source once, finds the new name in it and runs the
// transaction. ref overrides the locked one for both the fetch and the entry.
func (d Deps) Rename(m skills.Mutation, old, renamed string, ref *string, scan func() []skills.Holder) (string, []string, error) {
	skills.Recover(m.Scope)
	source, err := PlanRename(old, renamed, m.Scope)
	if err != nil {
		return "", nil, err
	}
	if ref == nil {
		ref = source.ref
	}
	tree, err := d.open(sourceRef(source.url, ref), nil, true)
	if err != nil {
		return "", nil, err
	}
	defer tree.Remove()

	dirs, err := skill.ScanSkills(tree.Root, skill.ScanOptions{MaxDepth: catalogMaxDepth, FullDepth: true}, nil)
	if err != nil {
		return "", nil, ErrCatalogScan
	}
	for _, dir := range dirs {
		parsed, err := skill.Parse(paths.Join(dir, "SKILL.md"))
		if err != nil || parsed.Name != renamed {
			continue
		}
		relative, ok := strings.CutPrefix(dir, tree.Root)
		if !ok {
			return "", nil, ErrCatalogScan
		}
		folder, err := skill.ParsePath(strings.Trim(strings.ReplaceAll(relative, "\\", "/"), "/"))
		if err != nil {
			return "", nil, ErrCatalogScan
		}
		path := skill.LockSkillFilePath(string(folder))
		file, _ := skillFile(tree.Root, path)
		oid := tree.Snapshot.CommitOID
		var hash string
		var installed []string
		err = d.decided(tree, old, m.Scope, func(recorded string, ask bool) (err error) {
			hash, installed, err = m.AcceptRename(skills.Rename{
				Old: old, New: renamed,
				Fetched: fetchedSkill(file, skill.LockSource{Source: source.source, SourceType: source.sourceType,
					SourceURL: source.url, Ref: ref}, path, oid, &renamed),
				Unchanged: func() error { return source.coordinates.Unchanged(old, m.Scope) },
				Scan:      scan,
				Recorded:  recorded, Ask: ask,
			})
			return err
		})
		return hash, installed, err
	}
	return "", nil, ErrNewNotFound
}

// RedactedDetail is a fetch failure's detail without credentials.
func RedactedDetail(e *FetchError) string { return git.RedactSourceCredentials(e.Detail) }
