package lock

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// LocalVersion is the schema version of the project lock.
const LocalVersion = 1

// LocalEntry is one skill in a project lock: no timestamps, to keep merges clean.
type LocalEntry struct {
	Source     string
	Ref        *string
	SourceType string
	// SkillPath is npx's "<repo-relative-dir>/SKILL.md".
	SkillPath    *string
	ComputedHash string
	RefCommit    *string // aghub only
	SourceURL    *string
	Extra        map[string]any
}

// LocalFile is <project>/skills-lock.json.
type LocalFile struct {
	Version uint32
	Skills  map[string]LocalEntry
	Extra   map[string]any
}

// NewLocalFile is an empty lock.
func NewLocalFile() *LocalFile {
	return &LocalFile{Version: LocalVersion, Skills: map[string]LocalEntry{}}
}

// ApplyComputedHash stores the source hash and reports whether it changed.
func (e *LocalEntry) ApplyComputedHash(hash string) bool {
	if e.ComputedHash == hash {
		return false
	}
	e.ComputedHash = hash
	return true
}

func (e LocalEntry) object() *Object {
	o := newObject()
	o.set("source", e.Source)
	o.optional("ref", e.Ref)
	o.set("sourceType", e.SourceType)
	o.optional("skillPath", e.SkillPath)
	o.set("computedHash", e.ComputedHash)
	o.optional("refCommit", e.RefCommit)
	o.optional("sourceUrl", e.SourceURL)
	o.flatten(e.Extra)
	return o
}

// MarshalJSON writes the entry as it appears in the lock file.
func (e LocalEntry) MarshalJSON() ([]byte, error) { return appendJSON(nil, e.object(), 0), nil }

func decodeLocalEntry(v any) (LocalEntry, error) {
	f := structFields(v)
	e := LocalEntry{
		Source:       f.string("source"),
		Ref:          f.optional("ref"),
		SourceType:   f.string("sourceType"),
		SkillPath:    f.optional("skillPath"),
		ComputedHash: f.string("computedHash"),
		RefCommit:    f.optional("refCommit"),
		SourceURL:    f.optional("sourceUrl"),
	}
	e.Extra = f.extra()
	return e, f.err
}

func (l *LocalFile) encode() []byte {
	o := newObject()
	o.set("version", json.Number(strconv.FormatUint(uint64(l.Version), 10)))
	o.set("skills", skillsObject(l.Skills, LocalEntry.object))
	o.flatten(l.Extra)
	return append(appendJSON(nil, o, 0), '\n')
}

// MarshalJSON writes the lock as it appears on disk, without the newline.
func (l *LocalFile) MarshalJSON() ([]byte, error) {
	return bytes.TrimSuffix(l.encode(), []byte("\n")), nil
}

func decodeLocal(data []byte) (*LocalFile, error) {
	return explain(data, localShape, decodeLocalFields)
}

func decodeLocalFields(data []byte) (*LocalFile, error) {
	v, err := ParseJSON(data)
	if err != nil {
		return nil, err
	}
	f := structFields(v)
	l := &LocalFile{Version: f.version(), Skills: decodeSkills(f, decodeLocalEntry)}
	l.Extra = f.extra()
	return l, f.err
}

// ReadLocal reads the project lock, failing open. An empty root means the
// working directory, here and below.
func ReadLocal(root string) *LocalFile {
	path := LocalPath(root)
	content, err := readText(path)
	if err != nil {
		return NewLocalFile()
	}
	l, err := decodeLocal([]byte(content))
	if err != nil {
		Warnf("project skill lock %s is not valid JSON (%v); reading it as empty", path, err)
		return NewLocalFile()
	}
	if l.Version < LocalVersion {
		return NewLocalFile()
	}
	return l
}

func loadLocalForModify(root string) (*LocalFile, error) {
	l, err := loadForModify(LocalPath(root), localLockFile, decodeLocal)
	if err != nil {
		return nil, err
	}
	if l == nil || l.Version < LocalVersion {
		return NewLocalFile(), nil
	}
	return l, nil
}

// ReadLocalChecked reads the project lock, failing closed.
func ReadLocalChecked(root string) (*LocalFile, error) {
	l, err := loadLocalForModify(root)
	if err != nil {
		return nil, forReading(localLockFile, err)
	}
	return l, nil
}

// WriteLocal replaces the project lock.
func WriteLocal(l *LocalFile, root string) error {
	return guarded("write project lock", Project(projectDir(root)), func() error {
		return AtomicWrite(LocalPath(root), l.encode())
	})
}

// ModifyLocal applies f under the mutation lock and writes only if it changed
// something. It refuses to touch a lock it cannot read.
func ModifyLocal(root string, f func(*LocalFile)) error {
	return guarded("modify project lock", Project(projectDir(root)), func() error {
		l, err := loadLocalForModify(root)
		if err != nil {
			return err
		}
		before := l.encode()
		f(l)
		if after := l.encode(); !bytes.Equal(before, after) {
			return AtomicWrite(LocalPath(root), after)
		}
		return nil
	})
}

// AddLocalSkill adds or replaces an entry and returns the one it replaced.
func AddLocalSkill(name string, entry LocalEntry, root string) (replaced *LocalEntry, err error) {
	err = ModifyLocal(root, func(l *LocalFile) {
		if existing, ok := l.Skills[name]; ok {
			replaced = &existing
			entry.Extra = mergeExtra(existing.Extra, entry.Extra)
		}
		l.Skills[name] = entry
	})
	if err != nil {
		return nil, err
	}
	return replaced, nil
}

// RemoveLocalSkill removes an entry and reports whether it existed.
func RemoveLocalSkill(name, root string) (removed bool, err error) {
	err = ModifyLocal(root, func(l *LocalFile) { removed = remove(l.Skills, name) })
	return removed, err
}

// RetainLocalSkills prunes the project lock to the skill folders present on disk.
func RetainLocalSkills(present map[string]bool, root string) (removed []string, err error) {
	err = ModifyLocal(root, func(l *LocalFile) { removed = retain(l.Skills, present) })
	return removed, err
}
