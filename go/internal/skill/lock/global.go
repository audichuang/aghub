package lock

import (
	"bytes"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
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

func (e GlobalEntry) object() *jsonc.Object {
	o := jsonc.NewObject()
	o.Set("source", e.Source)
	o.Set("sourceType", e.SourceType)
	o.Set("sourceUrl", e.SourceURL)
	setOptional(o, "ref", e.Ref)
	setOptional(o, "skillPath", e.SkillPath)
	o.Set("skillFolderHash", e.SkillFolderHash)
	setOptional(o, "contentHash", e.ContentHash)
	setOptional(o, "refCommit", e.RefCommit)
	o.Set("installedAt", e.InstalledAt)
	o.Set("updatedAt", e.UpdatedAt)
	setOptional(o, "pluginName", e.PluginName)
	flatten(o, e.Extra)
	return o
}

// MarshalJSON writes the entry as it appears in the lock file.
func (e GlobalEntry) MarshalJSON() ([]byte, error) { return output.Marshal(e.object()) }

func decodeGlobalEntry(o *jsonc.Object) GlobalEntry {
	return GlobalEntry{
		Source:          *take[string](o, "source"),
		SourceType:      *take[string](o, "sourceType"),
		SourceURL:       *take[string](o, "sourceUrl"),
		Ref:             take[string](o, "ref"),
		SkillPath:       take[string](o, "skillPath"),
		SkillFolderHash: *take[string](o, "skillFolderHash"),
		ContentHash:     take[string](o, "contentHash"),
		RefCommit:       take[string](o, "refCommit"),
		InstalledAt:     *take[string](o, "installedAt"),
		UpdatedAt:       *take[string](o, "updatedAt"),
		PluginName:      take[string](o, "pluginName"),
		Extra:           extra(o),
	}
}

func (l *GlobalFile) encode() []byte {
	o := jsonc.NewObject()
	o.Set("version", version(l.Version))
	o.Set("skills", skillsObject(l.Skills, GlobalEntry.object))
	if d := l.Dismissed; d != nil {
		prompts := jsonc.NewObject()
		if d.FindSkillsPrompt != nil {
			prompts.Set("findSkillsPrompt", *d.FindSkillsPrompt)
		}
		flatten(prompts, d.Extra)
		o.Set("dismissed", prompts)
	}
	if l.LastSelectedAgents != nil {
		agents := []any{}
		for _, a := range *l.LastSelectedAgents {
			agents = append(agents, a)
		}
		o.Set("lastSelectedAgents", agents)
	}
	flatten(o, l.Extra)
	return encode(o)
}

// MarshalJSON writes the lock as it appears on disk, without the newline.
func (l *GlobalFile) MarshalJSON() ([]byte, error) {
	return bytes.TrimSuffix(l.encode(), []byte("\n")), nil
}

// decodeGlobal parses any version; callers apply the old-format wipe.
func decodeGlobal(data []byte) (*GlobalFile, error) {
	v, err := jsonc.Decode(data, globalType)
	if err != nil {
		return nil, err
	}
	o := v.(*jsonc.Object)
	l := &GlobalFile{Version: takeVersion(o), Skills: takeSkills(o, decodeGlobalEntry)}
	if d := take[*jsonc.Object](o, "dismissed"); d != nil {
		l.Dismissed = &DismissedPrompts{FindSkillsPrompt: take[bool](*d, "findSkillsPrompt"), Extra: extra(*d)}
	}
	if list := take[[]any](o, "lastSelectedAgents"); list != nil {
		agents := []string{}
		for _, agent := range *list {
			agents = append(agents, agent.(string))
		}
		l.LastSelectedAgents = &agents
	}
	l.Extra = extra(o)
	return l, nil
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
