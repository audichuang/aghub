package skill

import (
	"errors"
	"strings"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/unidata"
)

// RepoSkill is a skill found in a source repository.
type RepoSkill struct {
	Name        string
	FullPath    string
	RelativeDir string // "/"-separated, "" for the repo root
}

// ErrNoSkillsFound: the repository holds no parseable skill.
var ErrNoSkillsFound = errors.New("No skills found in source repository")

// SkillsNotFoundError lists requested names the repository does not have.
type SkillsNotFoundError struct{ Missing, Available string }

func (e *SkillsNotFoundError) Error() string {
	return "Requested skills not found: " + e.Missing + ". Available skills: " + e.Available
}

// LockSkillFilePath is the skillPath recorded in a lock entry.
func LockSkillFilePath(relativeDir string) string {
	if relativeDir == "" {
		return "SKILL.md"
	}
	return relativeDir + "/SKILL.md"
}

// DiscoverRepoSkills finds the skills of a fetched repository and selects the
// requested ones. No ignore rules: a fetched tree holds only committed files.
func DiscoverRepoSkills(root string, requested []string, installAll bool) ([]RepoSkill, error) {
	dirs, err := ScanSkills(root, ScanOptions{MaxDepth: 10, FullDepth: true}, nil)
	if err != nil {
		var scan *ScanError
		if errors.As(err, &scan) {
			variant := "PathNotFound"
			if scan.Denied {
				variant = "PermissionDenied"
			}
			return nil, errors.New("Failed to scan repository for skills: " + variant + "(" + jsonc.Quote(paths.Native(scan.Path)) + ")")
		}
		return nil, err
	}
	var found []RepoSkill
	for _, path := range dirs {
		parsed, err := Parse(path)
		if err != nil {
			continue
		}
		rel, ok := paths.StripPrefix(path, root)
		if !ok {
			return nil, errors.New("Failed to determine repo-relative skill path '" + paths.Native(path) + "' from '" + paths.Native(root) + "'")
		}
		dir := strings.ReplaceAll(lossy(strings.Join(paths.Components(rel), "/")), `\`, "/")
		found = append(found, RepoSkill{parsed.Name, path, dir})
	}
	return SelectRepoSkills(found, requested, installAll, func(s RepoSkill) string { return s.Name })
}

// SelectRepoSkills picks the requested names (case-insensitively), or all of
// them when nothing is requested or installAll is set.
func SelectRepoSkills[T any](found []T, requested []string, installAll bool, name func(T) string) ([]T, error) {
	if len(found) == 0 {
		return nil, ErrNoSkillsFound
	}
	if installAll || len(requested) == 0 {
		return found, nil
	}
	var selected []T
	var missing []string
next:
	for _, want := range requested {
		lower := unidata.Lower(want)
		for _, s := range found {
			if unidata.Lower(name(s)) == lower {
				selected = append(selected, s)
				continue next
			}
		}
		missing = append(missing, want)
	}
	if len(missing) > 0 {
		var available []string
		for _, s := range found {
			available = append(available, name(s))
		}
		return nil, &SkillsNotFoundError{strings.Join(missing, ", "), strings.Join(available, ", ")}
	}
	return selected, nil
}

// LockSource is where an installed skill came from.
type LockSource struct {
	Source, SourceType, SourceURL string
	Ref                           *string
}

// WriteGlobalInstallLock hashes sourceDir (the source folder, not the installed
// copy) and records it in the global lock, returning the entry it replaced.
func WriteGlobalInstallLock(name string, source LockSource, skillPath *string, sourceDir string, refCommit *string) (*lock.GlobalEntry, error) {
	hash, err := FolderHash(sourceDir)
	if err != nil {
		return nil, err
	}
	return WriteGlobalInstallLockHashed(name, source, skillPath, hash, refCommit)
}

// WriteGlobalInstallLockHashed is WriteGlobalInstallLock with a known hash.
func WriteGlobalInstallLockHashed(name string, source LockSource, skillPath *string, contentHash string, refCommit *string) (*lock.GlobalEntry, error) {
	return lock.AddSkill(name, lock.GlobalEntry{
		Source:      source.Source,
		SourceType:  source.SourceType,
		SourceURL:   source.SourceURL,
		Ref:         source.Ref,
		SkillPath:   skillPath,
		ContentHash: &contentHash, // SkillFolderHash stays empty
		RefCommit:   refCommit,
	})
}

// WriteProjectInstallLock is WriteGlobalInstallLock for the project lock.
func WriteProjectInstallLock(name string, source LockSource, skillPath *string, sourceDir, root string, refCommit *string) (*lock.LocalEntry, error) {
	hash, err := FolderHash(sourceDir)
	if err != nil {
		return nil, err
	}
	return WriteProjectInstallLockHashed(name, source, skillPath, hash, root, refCommit)
}

// WriteProjectInstallLockHashed is WriteProjectInstallLock with a known hash.
func WriteProjectInstallLockHashed(name string, source LockSource, skillPath *string, computedHash, root string, refCommit *string) (*lock.LocalEntry, error) {
	entry := lock.LocalEntry{
		Source:       source.Source,
		Ref:          source.Ref,
		SourceType:   source.SourceType,
		SkillPath:    skillPath,
		ComputedHash: computedHash,
		RefCommit:    refCommit,
	}
	// Local sources are never recorded as a URL.
	if url := strings.TrimSpace(source.SourceURL); url != "" && !strings.EqualFold(source.SourceType, "local") {
		entry.SourceURL = &url
	}
	return lock.AddLocalSkill(name, entry, root)
}
