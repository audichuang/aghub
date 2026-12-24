package skills

import (
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// LockEntry is a record of either lock, global or of a project.
type LockEntry struct {
	Name, Source, SourceType, SourceURL, Hash string
	SkillPath                                 string // within the repository; global only
}

// GlobalEntries are the records of the global lock.
func GlobalEntries(lock api.GlobalSkillLockResponse) []LockEntry {
	var out []LockEntry
	for _, x := range lock.Skills {
		hash := x.SkillFolderHash
		if x.ContentHash != nil && *x.ContentHash != "" {
			hash = *x.ContentHash
		}
		out = append(out, LockEntry{x.Name, x.Source, x.SourceType, x.SourceURL, hash, deref(x.SkillPath)})
	}
	return out
}

// ProjectEntries are the records of a project's lock.
func ProjectEntries(lock api.ProjectSkillLockResponse) []LockEntry {
	var out []LockEntry
	for _, x := range lock.Skills {
		out = append(out, LockEntry{Name: x.Name, Source: x.Source, SourceType: x.SourceType, Hash: x.ComputedHash})
	}
	return out
}

// Link is where the record's source can be opened, derived for a GitHub one
// that stores none; "" for no address.
func (e LockEntry) Link() string {
	if e.SourceURL == "" && e.SourceType == "github" && e.Source != "" {
		return "https://github.com/" + strings.TrimPrefix(e.Source, "github/")
	}
	return e.SourceURL
}

// Binding is what a credential is bound to for this record.
func (e LockEntry) Binding(scope string) string {
	if scope == "project" {
		return e.Source
	}
	return e.SourceURL
}
