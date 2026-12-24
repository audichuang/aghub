package lock

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// GlobalVersion is the schema version of the global lock.
const GlobalVersion = 3

// GlobalEntry is one installed skill in the global lock. Field order is the
// order written.
type GlobalEntry struct {
	Source     string
	SourceType string
	SourceURL  string
	Ref        *string
	SkillPath  *string
	// SkillFolderHash is npx's GitHub tree SHA; aghub leaves it empty.
	SkillFolderHash string
	ContentHash     *string // aghub's source folder hash
	RefCommit       *string // aghub: commit of the ref at install/update time
	InstalledAt     string
	UpdatedAt       string
	PluginName      *string // written by npx only
	// Extra holds fields this type does not model; every rewrite keeps them.
	Extra map[string]any
}

// DismissedPrompts records prompts not to show again.
type DismissedPrompts struct {
	FindSkillsPrompt *bool
	Extra            map[string]any
}

// GlobalFile is the global lock file.
type GlobalFile struct {
	Version            uint32
	Skills             map[string]GlobalEntry
	Dismissed          *DismissedPrompts
	LastSelectedAgents *[]string
	Extra              map[string]any
}

// NewGlobalFile is an empty lock.
func NewGlobalFile() *GlobalFile {
	return &GlobalFile{Version: GlobalVersion, Skills: map[string]GlobalEntry{}}
}

// Now is the current time as chrono's Utc::now().to_rfc3339() writes it.
func Now() string { return rfc3339(time.Now()) }

func rfc3339(t time.Time) string {
	t = t.UTC()
	layout := "2006-01-02T15:04:05"
	switch n := t.Nanosecond(); {
	case n == 0:
	case n%1_000_000 == 0:
		layout += ".000"
	case n%1_000 == 0:
		layout += ".000000"
	default:
		layout += ".000000000"
	}
	return t.Format(layout) + "+00:00"
}

// ApplyContentHash stores aghub's source hash and empties SkillFolderHash (the
// two are never both set), bumping UpdatedAt. It reports whether it changed.
func (e *GlobalEntry) ApplyContentHash(hash, now string) bool {
	if e.ContentHash != nil && *e.ContentHash == hash && e.SkillFolderHash == "" {
		return false
	}
	e.ContentHash, e.SkillFolderHash, e.UpdatedAt = &hash, "", now
	return true
}

func (e GlobalEntry) object() *Object {
	o := newObject()
	o.set("source", e.Source)
	o.set("sourceType", e.SourceType)
	o.set("sourceUrl", e.SourceURL)
	o.optional("ref", e.Ref)
	o.optional("skillPath", e.SkillPath)
	o.set("skillFolderHash", e.SkillFolderHash)
	o.optional("contentHash", e.ContentHash)
	o.optional("refCommit", e.RefCommit)
	o.set("installedAt", e.InstalledAt)
	o.set("updatedAt", e.UpdatedAt)
	o.optional("pluginName", e.PluginName)
	o.flatten(e.Extra)
	return o
}

// MarshalJSON writes the entry as it appears in the lock file.
func (e GlobalEntry) MarshalJSON() ([]byte, error) { return appendJSON(nil, e.object(), 0), nil }

func decodeGlobalEntry(v any) (GlobalEntry, error) {
	f := structFields(v)
	e := GlobalEntry{
		Source:          f.string("source"),
		SourceType:      f.string("sourceType"),
		SourceURL:       f.string("sourceUrl"),
		Ref:             f.optional("ref"),
		SkillPath:       f.optional("skillPath"),
		SkillFolderHash: f.string("skillFolderHash"),
		ContentHash:     f.optional("contentHash"),
		RefCommit:       f.optional("refCommit"),
		InstalledAt:     f.string("installedAt"),
		UpdatedAt:       f.string("updatedAt"),
		PluginName:      f.optional("pluginName"),
	}
	e.Extra = f.extra()
	return e, f.err
}

// skillsObject writes the skills map in BTreeMap order.
func skillsObject[E any](skills map[string]E, object func(E) *Object) *Object {
	o := newObject()
	for _, name := range slices.Sorted(maps.Keys(skills)) {
		o.set(name, object(skills[name]))
	}
	return o
}

func decodeSkills[E any](f *fields, decode func(any) (E, error)) map[string]E {
	v, _ := f.take("skills")
	o, ok := v.(*Object)
	if !ok {
		f.err = errJSON
		return nil
	}
	out := map[string]E{}
	for _, name := range o.Keys {
		for _, v := range append(o.overwritten[name], o.Values[name]) {
			entry, err := decode(v)
			if err != nil {
				f.err = err
			}
			out[name] = entry
		}
	}
	return out
}

func (l *GlobalFile) encode() []byte {
	o := newObject()
	o.set("version", json.Number(strconv.FormatUint(uint64(l.Version), 10)))
	o.set("skills", skillsObject(l.Skills, GlobalEntry.object))
	if d := l.Dismissed; d != nil {
		prompts := newObject()
		if d.FindSkillsPrompt != nil {
			prompts.set("findSkillsPrompt", *d.FindSkillsPrompt)
		}
		prompts.flatten(d.Extra)
		o.set("dismissed", prompts)
	}
	if l.LastSelectedAgents != nil {
		agents := []any{}
		for _, a := range *l.LastSelectedAgents {
			agents = append(agents, a)
		}
		o.set("lastSelectedAgents", agents)
	}
	o.flatten(l.Extra)
	// 2-space pretty plus a trailing newline.
	return append(appendJSON(nil, o, 0), '\n')
}

// MarshalJSON writes the lock as it appears on disk, without the newline.
func (l *GlobalFile) MarshalJSON() ([]byte, error) {
	return bytes.TrimSuffix(l.encode(), []byte("\n")), nil
}

// decodeGlobal parses any version; callers apply the old-format wipe.
func decodeGlobal(data []byte) (*GlobalFile, error) {
	return explain(data, globalShape, decodeGlobalFields)
}

func decodeGlobalFields(data []byte) (*GlobalFile, error) {
	v, err := ParseJSON(data)
	if err != nil {
		return nil, err
	}
	f := structFields(v)
	l := &GlobalFile{Version: f.version(), Skills: decodeSkills(f, decodeGlobalEntry)}
	if d, _ := f.take("dismissed"); d != nil {
		p := structFields(d)
		l.Dismissed = &DismissedPrompts{}
		if b, _ := p.take("findSkillsPrompt"); b != nil {
			value, ok := b.(bool)
			if !ok {
				f.err = errJSON
			}
			l.Dismissed.FindSkillsPrompt = &value
		}
		l.Dismissed.Extra = p.extra()
		if p.err != nil {
			f.err = p.err
		}
	}
	if a, _ := f.take("lastSelectedAgents"); a != nil {
		list, ok := a.([]any)
		if !ok {
			f.err = errJSON
		}
		agents := []string{}
		for _, item := range list {
			s, ok := item.(string)
			if !ok {
				f.err = errJSON
			}
			agents = append(agents, s)
		}
		l.LastSelectedAgents = &agents
	}
	l.Extra = f.extra()
	return l, f.err
}

// ReadGlobal reads the global lock, failing open: a missing, unreadable,
// unparseable or pre-v3 file reads as empty.
func ReadGlobal() *GlobalFile {
	path := GlobalPath()
	content, err := readText(path)
	if err != nil {
		return NewGlobalFile()
	}
	l, err := decodeGlobal([]byte(content))
	if err != nil {
		Warnf("global skill lock %s is not valid JSON (%v); reading it as empty", path, err)
		return NewGlobalFile()
	}
	if l.Version < GlobalVersion {
		return NewGlobalFile()
	}
	return l
}

func loadGlobalForModify() (*GlobalFile, error) {
	l, err := loadForModify(GlobalPath(), globalLockFile, decodeGlobal)
	if err != nil {
		return nil, err
	}
	if l == nil || l.Version < GlobalVersion {
		return NewGlobalFile(), nil
	}
	return l, nil
}

// ReadGlobalChecked reads the global lock, failing closed, for commands that
// present its contents as their answer.
func ReadGlobalChecked() (*GlobalFile, error) {
	l, err := loadGlobalForModify()
	if err != nil {
		return nil, forReading(globalLockFile, err)
	}
	return l, nil
}

// rmw serializes read-modify-write between goroutines; the Guard only excludes
// other processes.
var rmw sync.Mutex

func guarded(op string, scope Scope, f func() error) error {
	g, err := Acquire(op, scope)
	if err != nil {
		return err
	}
	defer g.Release()
	rmw.Lock()
	defer rmw.Unlock()
	return f()
}

// WriteGlobal replaces the global lock.
func WriteGlobal(l *GlobalFile) error {
	return guarded("write global lock", Global, func() error { return AtomicWrite(GlobalPath(), l.encode()) })
}

// ModifyGlobal applies f under the mutation lock and writes only if it changed
// something. It refuses to touch a lock it cannot read.
func ModifyGlobal(f func(*GlobalFile)) error {
	return guarded("modify global lock", Global, func() error {
		l, err := loadGlobalForModify()
		if err != nil {
			return err
		}
		before := l.encode()
		f(l)
		if after := l.encode(); !bytes.Equal(before, after) {
			return AtomicWrite(GlobalPath(), after)
		}
		return nil
	})
}

// mergeExtra is existing's unmodelled fields overlaid with incoming's.
func mergeExtra(existing, incoming map[string]any) map[string]any {
	out := map[string]any{}
	maps.Copy(out, existing)
	maps.Copy(out, incoming)
	return out
}

// AddSkill adds or replaces an entry and returns the one it replaced, or nil
// when it created it: the receipt a caller needs to roll its write back.
func AddSkill(name string, entry GlobalEntry) (replaced *GlobalEntry, err error) {
	err = ModifyGlobal(func(l *GlobalFile) {
		now := Now()
		if existing, ok := l.Skills[name]; ok {
			replaced = &existing
			entry.InstalledAt = existing.InstalledAt
			if entry.PluginName == nil {
				entry.PluginName = existing.PluginName
			}
			entry.Extra = mergeExtra(existing.Extra, entry.Extra)
		} else {
			entry.InstalledAt = now
		}
		entry.UpdatedAt = now
		l.Skills[name] = entry
	})
	if err != nil {
		return nil, err
	}
	return replaced, nil
}

func remove[E any](skills map[string]E, name string) bool {
	_, ok := skills[name]
	delete(skills, name)
	return ok
}

// retain drops entries with no folder among present and returns their names.
func retain[E any](skills map[string]E, present map[string]bool) []string {
	var removed []string
	for _, name := range slices.Sorted(maps.Keys(skills)) {
		if !sanitize.PresentOnDisk(name, present) {
			removed = append(removed, name)
			delete(skills, name)
		}
	}
	return removed
}

// RemoveSkill removes an entry and reports whether it existed.
func RemoveSkill(name string) (removed bool, err error) {
	err = ModifyGlobal(func(l *GlobalFile) { removed = remove(l.Skills, name) })
	return removed, err
}

// RetainSkills prunes the lock to the skill folders present on disk.
func RetainSkills(present map[string]bool) (removed []string, err error) {
	err = ModifyGlobal(func(l *GlobalFile) { removed = retain(l.Skills, present) })
	return removed, err
}

// GetSkill returns the entry, or nil.
func GetSkill(name string) *GlobalEntry {
	if e, ok := ReadGlobal().Skills[name]; ok {
		return &e
	}
	return nil
}

// SkillsBySource groups skill names (sorted) by source.
func SkillsBySource() map[string][]string {
	skills := ReadGlobal().Skills
	out := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(skills)) {
		out[skills[name].Source] = append(out[skills[name].Source], name)
	}
	return out
}

// IsPromptDismissed reports whether the prompt was dismissed.
func IsPromptDismissed(key string) bool {
	d := ReadGlobal().Dismissed
	return key == "findSkillsPrompt" && d != nil && d.FindSkillsPrompt != nil && *d.FindSkillsPrompt
}

// DismissPrompt marks a prompt as dismissed.
func DismissPrompt(key string) error {
	return ModifyGlobal(func(l *GlobalFile) {
		if l.Dismissed == nil {
			l.Dismissed = &DismissedPrompts{}
		}
		if key == "findSkillsPrompt" {
			yes := true
			l.Dismissed.FindSkillsPrompt = &yes
		}
	})
}

// LastSelectedAgents returns the saved selection, or nil if none was saved.
func LastSelectedAgents() *[]string { return ReadGlobal().LastSelectedAgents }

// SaveSelectedAgents saves the selection.
func SaveSelectedAgents(agents []string) error {
	return ModifyGlobal(func(l *GlobalFile) { l.LastSelectedAgents = &agents })
}
