package lock

import "strings"

// Entry is one skill of either lock file, for callers that have a Scope and do
// not care which of the two it means.
type Entry struct {
	Source, SourceType string
	// SourceURL is never nil in an entry of the global lock.
	SourceURL, Ref, SkillPath, RefCommit *string
	// Hash is the global contentHash or the project computedHash.
	Hash *string
	// FolderHash is npx's tree SHA, which only the global lock holds.
	FolderHash string
	Extra      map[string]any

	// Only the global lock records these; a rewrite carries them through.
	installedAt, updatedAt string
	pluginName             *string
}

// URL is the recorded source URL, "" for none.
func (e Entry) URL() string {
	if e.SourceURL == nil {
		return ""
	}
	return *e.SourceURL
}

// Entry is e in the shape both locks share.
func (e GlobalEntry) Entry() Entry {
	return Entry{Source: e.Source, SourceType: e.SourceType, SourceURL: &e.SourceURL, Ref: e.Ref, SkillPath: e.SkillPath,
		RefCommit: e.RefCommit, Hash: e.ContentHash, FolderHash: e.SkillFolderHash, Extra: e.Extra,
		installedAt: e.InstalledAt, updatedAt: e.UpdatedAt, pluginName: e.PluginName}
}

// Entry is e in the shape both locks share.
func (e LocalEntry) Entry() Entry {
	return Entry{Source: e.Source, SourceType: e.SourceType, SourceURL: e.SourceURL, Ref: e.Ref, SkillPath: e.SkillPath,
		RefCommit: e.RefCommit, Hash: &e.ComputedHash, Extra: e.Extra}
}

func (e Entry) global() GlobalEntry {
	return GlobalEntry{Source: e.Source, SourceType: e.SourceType, SourceURL: e.URL(), Ref: e.Ref, SkillPath: e.SkillPath,
		SkillFolderHash: e.FolderHash, ContentHash: e.Hash, RefCommit: e.RefCommit, InstalledAt: e.installedAt,
		UpdatedAt: e.updatedAt, PluginName: e.pluginName, Extra: e.Extra}
}

func (e Entry) local() LocalEntry {
	hash := ""
	if e.Hash != nil {
		hash = *e.Hash
	}
	return LocalEntry{Source: e.Source, SourceType: e.SourceType, SourceURL: e.SourceURL, Ref: e.Ref, SkillPath: e.SkillPath,
		ComputedHash: hash, RefCommit: e.RefCommit, Extra: e.Extra}
}

// ApplyHash stores the source hash of replaced content.
func (e *Entry) ApplyHash(hash, now string) {
	g := e.global()
	g.ApplyContentHash(hash, now)
	e.Hash, e.FolderHash, e.updatedAt = g.ContentHash, g.SkillFolderHash, g.UpdatedAt
}

// ApplyRefCommit records the commit the content was found at.
func (e *Entry) ApplyRefCommit(commit, now string) {
	if e.RefCommit == nil || *e.RefCommit != commit {
		e.RefCommit, e.updatedAt = &commit, now
	}
}

func convert[A, B any](entries map[string]A, to func(A) B) map[string]B {
	out := make(map[string]B, len(entries))
	for name, e := range entries {
		out[name] = to(e)
	}
	return out
}

// For is the scope of a project root, the global one when there is none.
func For(root string) Scope {
	if root == "" {
		return Global
	}
	return Project(root)
}

// Read reads the scope's lock, failing open as ReadGlobal and ReadLocal do.
func Read(s Scope) map[string]Entry {
	if s.local {
		return convert(ReadLocal(s.project).Skills, LocalEntry.Entry)
	}
	return convert(ReadGlobal().Skills, GlobalEntry.Entry)
}

// ReadChecked is Read failing closed.
func ReadChecked(s Scope) (map[string]Entry, error) {
	if s.local {
		l, err := ReadLocalChecked(s.project)
		if err != nil {
			return nil, err
		}
		return convert(l.Skills, LocalEntry.Entry), nil
	}
	l, err := ReadGlobalChecked()
	if err != nil {
		return nil, err
	}
	return convert(l.Skills, GlobalEntry.Entry), nil
}

// Modify is ModifyGlobal or ModifyLocal over the scope's entries: f may change,
// add and delete them.
func Modify(s Scope, f func(map[string]Entry)) error {
	if s.local {
		return ModifyLocal(s.project, func(l *LocalFile) {
			entries := convert(l.Skills, LocalEntry.Entry)
			f(entries)
			l.Skills = convert(entries, Entry.local)
		})
	}
	return ModifyGlobal(func(l *GlobalFile) {
		entries := convert(l.Skills, GlobalEntry.Entry)
		f(entries)
		l.Skills = convert(entries, Entry.global)
	})
}

// Update changes the entry of name, if there is one.
func Update(s Scope, name string, f func(*Entry)) (found bool, err error) {
	err = Modify(s, func(entries map[string]Entry) {
		var e Entry
		if e, found = entries[name]; found {
			f(&e)
			entries[name] = e
		}
	})
	return found, err
}

// Retain prunes the scope's lock to the skill folders present on disk.
func Retain(s Scope, present map[string]bool) (removed []string, err error) {
	if s.local {
		return RetainLocalSkills(present, s.project)
	}
	return RetainSkills(present)
}

// Record adds or replaces the entry of an install and returns the one it
// replaced, or nil when it created it: see AddSkill and AddLocalSkill.
func Record(s Scope, name string, e Entry) (replaced *Entry, err error) {
	var old Entry
	if s.local {
		local := e.local()
		// A project lock never records a local source as a URL.
		if url := strings.TrimSpace(e.URL()); url == "" || strings.EqualFold(e.SourceType, "local") {
			local.SourceURL = nil
		} else {
			local.SourceURL = &url
		}
		was, err := AddLocalSkill(name, local, s.project)
		if err != nil || was == nil {
			return nil, err
		}
		old = was.Entry()
	} else {
		was, err := AddSkill(name, e.global())
		if err != nil || was == nil {
			return nil, err
		}
		old = was.Entry()
	}
	return &old, nil
}
