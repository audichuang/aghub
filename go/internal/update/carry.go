package update

import (
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skills"
)

// lockEntries reads a scope's lock with project entries in the global shape.
func lockEntries(scope model.WriteScope) map[string]lock.GlobalEntry {
	if scope.ProjectRoot == "" {
		return lock.ReadGlobal().Skills
	}
	out := map[string]lock.GlobalEntry{}
	for name, e := range lock.ReadLocal(scope.ProjectRoot).Skills {
		url := ""
		if e.SourceURL != nil {
			url = *e.SourceURL
		}
		out[name] = lock.GlobalEntry{Source: e.Source, SourceType: e.SourceType, SourceURL: url, Ref: e.Ref,
			SkillPath: e.SkillPath, RefCommit: e.RefCommit, ContentHash: &e.ComputedHash, Extra: e.Extra}
	}
	return out
}

// CarryLock decides what a copy of name from one scope into another records
// there. Call it with both scopes locked. The recorded owner rides along only
// when it names its host (a guess would feed the update flow) and holds no
// credentials (people commit a project lock); any other is copied untracked.
func CarryLock(name string, from, to model.WriteScope) skills.CopyLock {
	owner, tracked := lockEntries(from)[name]
	if !tracked {
		return skills.CopyLock{}
	}
	source := skill.LockSource{Source: owner.Source, SourceType: owner.SourceType, SourceURL: owner.SourceURL, Ref: owner.Ref}
	clone, known := knownCloneSource(owner.Source, &owner.SourceURL, owner.SourceType)
	if !known || git.SourceHasCredentials(owner.Source) || git.SourceHasCredentials(owner.SourceURL) {
		return skills.CopyLock{Source: &source, NoWrite: true}
	}
	if to.ProjectRoot == "" {
		source.SourceURL = clone
	} else {
		source.SourceURL = projectLockURL(source)
	}
	// The stored hash, never one of the copy: hashing a local edit would record
	// it as the upstream baseline. An unknown one stays unknown.
	hash := skill.EmptySkillsLockDigest
	if !skill.LockHashUnknown(owner.ContentHash) {
		hash = *owner.ContentHash
	}
	return skills.CopyLock{Source: &source, SkillPath: owner.SkillPath, RefCommit: owner.RefCommit, Hash: hash,
		UpstreamName: lock.UpstreamName(owner.Extra), Installed: skills.InstalledHash(owner.Extra, hash),
		Refusal: oneRefCohort(name, clone, owner.Ref, to)}
}

// projectLockURL is the sourceUrl a project entry records: "" for a GitHub
// shorthand every reader rebuilds, as npx writes it.
func projectLockURL(source skill.LockSource) string {
	url := strings.TrimSpace(source.SourceURL)
	rebuilt := reconstructSourceURL(source.Source, source.SourceType)
	same := rebuilt == url || !strings.HasSuffix(url, ".git") && rebuilt == strings.TrimRight(url, "/")+".git"
	if same && asciiLower(source.SourceType) == "github" && !carriesAuthority(source.Source) {
		return ""
	}
	return source.SourceURL
}

// oneRefCohort refuses to pin the destination's entries of one source to more
// than one ref, which `source sync` then refuses as a whole.
func oneRefCohort(name, want string, ref *string, to model.WriteScope) error {
	compare := func(a, b *string) int {
		switch {
		case a != nil && b != nil:
			return strings.Compare(*a, *b)
		case a == b:
			return 0
		case a == nil:
			return -1
		}
		return 1
	}
	var recorded []*string
	for _, e := range lockEntries(to) {
		if e.SkillPath != nil && sourceMatches(want, e.Source, &e.SourceURL, e.SourceType) {
			recorded = append(recorded, e.Ref)
		}
	}
	slices.SortFunc(recorded, compare)
	recorded = slices.CompactFunc(recorded, func(a, b *string) bool { return compare(a, b) == 0 })
	if len(recorded) == 0 || len(recorded) == 1 && compare(recorded[0], ref) == 0 {
		return nil
	}
	spell := func(r *string) string {
		if r == nil {
			return "'the default branch'"
		}
		return "'" + *r + "'"
	}
	var pins []string
	for _, r := range recorded {
		pins = append(pins, spell(r))
	}
	return model.ValidationFailed("Skill '" + name + "' is pinned to " + spell(ref) + " at its source, but this source is pinned to " +
		strings.Join(pins, ", ") + " in the destination scope; nothing was written. Run `source sync --ref` there to put its skills on one ref first")
}
