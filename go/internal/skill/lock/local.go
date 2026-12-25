package lock

import (
	"bytes"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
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

func (e LocalEntry) object() *jsonc.Object {
	o := jsonc.NewObject()
	o.Set("source", e.Source)
	setOptional(o, "ref", e.Ref)
	o.Set("sourceType", e.SourceType)
	setOptional(o, "skillPath", e.SkillPath)
	o.Set("computedHash", e.ComputedHash)
	setOptional(o, "refCommit", e.RefCommit)
	setOptional(o, "sourceUrl", e.SourceURL)
	flatten(o, e.Extra)
	return o
}

// MarshalJSON writes the entry as it appears in the lock file.
func (e LocalEntry) MarshalJSON() ([]byte, error) { return output.Marshal(e.object()) }

func decodeLocalEntry(o *jsonc.Object) LocalEntry {
	return LocalEntry{
		Source:       *take[string](o, "source"),
		Ref:          take[string](o, "ref"),
		SourceType:   *take[string](o, "sourceType"),
		SkillPath:    take[string](o, "skillPath"),
		ComputedHash: *take[string](o, "computedHash"),
		RefCommit:    take[string](o, "refCommit"),
		SourceURL:    take[string](o, "sourceUrl"),
		Extra:        extra(o),
	}
}

func (l *LocalFile) encode() []byte {
	o := jsonc.NewObject()
	o.Set("version", version(l.Version))
	o.Set("skills", skillsObject(l.Skills, LocalEntry.object))
	flatten(o, l.Extra)
	return encode(o)
}

// MarshalJSON writes the lock as it appears on disk, without the newline.
func (l *LocalFile) MarshalJSON() ([]byte, error) {
	return bytes.TrimSuffix(l.encode(), []byte("\n")), nil
}

func decodeLocal(data []byte) (*LocalFile, error) {
	v, err := jsonc.Decode(data, localType)
	if err != nil {
		return nil, err
	}
	o := v.(*jsonc.Object)
	return &LocalFile{Version: takeVersion(o), Skills: takeSkills(o, decodeLocalEntry), Extra: extra(o)}, nil
}

// ReadLocal reads the project lock, failing open. An empty root means the
// working directory, here and below.
func ReadLocal(root string) *LocalFile {
	path := LocalPath(root)
	content, err := paths.ReadText(path)
	if err != nil {
		return NewLocalFile()
	}
	l, err := decodeLocal([]byte(content))
	if err != nil {
		Warnf("project skill lock %s is not valid JSON (%v); reading it as empty", paths.Native(path), err)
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
