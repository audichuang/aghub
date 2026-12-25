package skills

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// MasterState is the state of <store>/<name>.
type MasterState string

// The master states.
const (
	MasterDir     MasterState = "dir"
	MasterLink    MasterState = "link"
	MasterMissing MasterState = "missing"
)

// LinkState is one agent's Referrer as the link audit reports it.
type LinkState string

// The link states. Withheld is "not granted", OrphanMaster a leftover Master
// with no lock entry and no slot.
const (
	Withheld         LinkState = "withheld"
	Unsupported      LinkState = "unsupported"
	Linked           LinkState = "linked"
	Missing          LinkState = "missing"
	Dangling         LinkState = "dangling"
	ForeignLink      LinkState = "foreignLink"
	RealPathConflict LinkState = "realPathConflict"
	Chain            LinkState = "chain"
	MasterUnusable   LinkState = "masterUnusable"
	Inaccessible     LinkState = "inaccessible"
	OrphanMaster     LinkState = "orphanMaster"
)

// Label is the table spelling, kebab-case.
func (s LinkState) Label() string {
	var b strings.Builder
	for _, r := range string(s) {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('-')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Remedy is the advice bucket of a broken Referrer, "" when nothing is wrong.
type Remedy int

// The remedies: reinstall or inspect, `repair`, replace the Master by hand,
// remove a leftover Master.
const (
	NoRemedy Remedy = iota
	Reinstall
	Relink
	ReplaceMaster
	LeftoverMaster
)

// Remedy is what fixes s.
func (s LinkState) Remedy() Remedy {
	switch s {
	case Withheld, Unsupported, Linked:
		return NoRemedy
	case Chain:
		return Relink
	case MasterUnusable:
		return ReplaceMaster
	case OrphanMaster:
		return LeftoverMaster
	}
	return Reinstall
}

// AgentLink is one agent's row of a link audit.
type AgentLink struct {
	Agent model.AgentType `json:"agent"`
	State LinkState       `json:"state"`
	Path  *string         `json:"path,omitempty"`
}

// LinkAudit is "notRequested", "verified" (every row healthy) or "issues".
type LinkAudit struct {
	State  string      `json:"state"`
	Agents []AgentLink `json:"agents,omitempty"`
}

// Label is the table cell.
func (a LinkAudit) Label() string {
	if a.State == notRequested {
		return "not-requested"
	}
	cells := make([]string, len(a.Agents))
	for i, row := range a.Agents {
		cells[i] = string(row.Agent) + ":" + row.State.Label()
	}
	return strings.Join(cells, ",")
}

const (
	notRequested = "notRequested"
	verified     = "verified"
	issues       = "issues"
)

// Row is one skill of the health report.
type Row struct {
	Scope  string `json:"scope"`
	Skill  string `json:"skill"`
	Source string `json:"source"`
	// Updatable hints that the source is a git repo.
	Updatable bool        `json:"updatable"`
	Master    MasterState `json:"master"`
	// Health is ok, orphan-lock, untracked, invalid-skill or master-is-symlink.
	Health    string    `json:"health"`
	LinkAudit LinkAudit `json:"linkAudit"`
}

// unhealthy are the health values --fail-on-issues gates on. untracked is a
// legitimate resting state.
func unhealthy(health string) bool {
	return health == "orphan-lock" || health == "invalid-skill" || health == "master-is-symlink"
}

// IssueAxis says what makes the row something to act on: "health", "links",
// "both", or "" when nothing does.
func (r Row) IssueAxis() string {
	switch health, links := unhealthy(r.Health), r.LinkAudit.State == issues; {
	case health && links:
		return "both"
	case health:
		return "health"
	case links:
		return "links"
	}
	return ""
}

type locked struct {
	source, sourceType string
	skillPath          *string
}

// readLock reads the scope's lock failing closed: an unreadable lock is an
// error, never "untracked".
func readLock(scope model.WriteScope) (map[string]locked, error) {
	out := map[string]locked{}
	var err error
	if scope.ProjectRoot == "" {
		var file *lock.GlobalFile
		if file, err = lock.ReadGlobalChecked(); err == nil {
			for name, e := range file.Skills {
				out[name] = locked{e.Source, e.SourceType, e.SkillPath}
			}
		}
	} else {
		var file *lock.LocalFile
		if file, err = lock.ReadLocalChecked(scope.ProjectRoot); err == nil {
			for name, e := range file.Skills {
				out[name] = locked{e.Source, e.SourceType, e.SkillPath}
			}
		}
	}
	if err != nil {
		return nil, &model.Error{Code: model.CodeIO, Message: "IO error: " + err.Error()}
	}
	return out, nil
}

// Report is the health of one scope: its lock reconciled against its Master
// store, plus a Referrer audit for agents when it is not nil.
func Report(scope model.WriteScope, roster []model.AgentType) ([]Row, error) {
	lockFile, err := readLock(scope)
	if err != nil {
		return nil, err
	}
	root, label := scope.ProjectRoot, "project"
	base := root
	if root == "" {
		label, base = "global", paths.Home()
		if base == "" {
			return nil, nil
		}
	}
	store := paths.Join(base, ".aghub")
	rows := buildRows(label, store, lockFile)
	if roster != nil {
		kind := model.ProjectOnly
		if root == "" {
			kind = model.GlobalOnly
		}
		for i := range rows {
			_, tracked := lockFile[rows[i].Skill]
			rows[i].LinkAudit = auditLinks(rows[i].Skill, store, root, kind, roster, tracked)
		}
	}
	return rows, nil
}

func buildRows(scope, store string, lockFile map[string]locked) []Row {
	var rows []Row
	claimed := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(lockFile)) {
		entry, dir := lockFile[name], sanitize.Name(name)
		claimed[dir] = true
		path := paths.Join(store, dir)
		state := masterState(path)
		valid := false
		if state == MasterDir {
			parsed, err := skill.ParseSkillDir(path)
			valid = err == nil && sanitize.Name(parsed.Name) == dir
		}
		source, fetchable := sourceDisplay(entry.source, entry.sourceType)
		rows = append(rows, Row{scope, name, source, fetchable && entry.skillPath != nil && valid,
			state, healthOf(true, state, valid), LinkAudit{State: notRequested}})
	}
	for _, dir := range storeDirs(store) {
		// A folder a lock key claims is that skill's row, valid or not.
		if claimed[dir] {
			continue
		}
		path := paths.Join(store, dir)
		state := masterState(path)
		name, valid := dir, false
		if parsed, err := skill.ParseSkillDir(path); err == nil && state == MasterDir && sanitize.Name(parsed.Name) == dir {
			name, valid = parsed.Name, true
		}
		rows = append(rows, Row{scope, name, "—", false, state, healthOf(false, state, valid), LinkAudit{State: notRequested}})
	}
	slices.SortStableFunc(rows, func(a, b Row) int { return strings.Compare(a.Skill, b.Skill) })
	return rows
}

// storeDirs names the directories and links in the store, aghub's own dot
// entries excepted.
func storeDirs(store string) []string {
	// An unlistable store yields no untracked rows, as in Rust.
	entries, _ := paths.ReadDir(store)
	var out []string
	for _, entry := range entries {
		name, path := entry.Name(), paths.Join(store, entry.Name())
		if (isLink(path) || paths.IsDir(path)) && utf8.ValidString(name) && !strings.HasPrefix(name, ".") {
			out = append(out, name)
		}
	}
	return out
}

func masterState(path string) MasterState {
	switch {
	case !entryExists(path):
		return MasterMissing
	case isLink(path):
		return MasterLink
	}
	return MasterDir
}

func healthOf(tracked bool, master MasterState, valid bool) string {
	switch {
	case master == MasterDir && !valid:
		return "invalid-skill"
	case master == MasterLink:
		return "master-is-symlink"
	case master == MasterMissing:
		return "orphan-lock"
	case tracked:
		return "ok"
	}
	return "untracked"
}

// sourceDisplay is the source column and whether aghub can re-fetch it.
func sourceDisplay(source, sourceType string) (string, bool) {
	// to_ascii_lowercase: these are all ASCII words.
	kind := asciiLower(sourceType)
	if kind == "local" || source == "" {
		return "local", false
	}
	updatable := kind == "github" || kind == "git" || kind == "gitlab"
	if kind == "github" {
		return source, updatable
	}
	return sourceType + ":" + source, updatable
}

func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// compatDirs are the read dirs that are not the agent's write slot, compared by
// entry identity. None without a write slot.
func compatDirs(write string, read []string) []string {
	if write == "" {
		return nil
	}
	slot := entryIdentity(write)
	return slices.DeleteFunc(slices.Clone(read), func(dir string) bool { return entryIdentity(dir) == slot })
}

// inspect renames ClassifyShape's answer for one skills dir.
func inspect(master, dir, name string) LinkState {
	slot := paths.Join(dir, sanitize.Name(name))
	// ClassifyShape reads an unreadable slot as absent; that is not "missing".
	if _, err := os.Lstat(slot); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return Inaccessible
		}
		return Missing
	}
	switch shape, _ := ClassifyShape(slot, master); shape {
	case ShapeConformant:
		return Linked
	case ShapeAbsent:
		return Missing
	case ShapeChain:
		return Chain
	case ShapeForeignTarget:
		return ForeignLink
	case ShapeDangling:
		return Dangling
	case ShapeMasterIsLink, ShapeMasterIsNotADir:
		return MasterUnusable
	}
	return RealPathConflict
}

func auditLinks(name, store, root string, scope model.ResourceScope, roster []model.AgentType, tracked bool) LinkAudit {
	master := paths.Join(store, sanitize.Name(name))
	audit := LinkAudit{State: verified}
	for _, id := range roster {
		d := agents.Get(id)
		row := AgentLink{Agent: id, State: Unsupported}
		if write := d.SkillWritePath(root, scope); write != "" {
			dir := write
			row.State = inspect(master, dir, name)
			// An empty write slot: look where else the agent reads.
			if row.State == Missing {
				for _, other := range compatDirs(write, d.SkillReadPaths(root, scope)) {
					if found := inspect(master, other, name); found != Missing {
						row.State, dir = found, other
						break
					}
				}
			}
			// Beside a reachable Master an empty slot is a choice or a leftover,
			// never a missing link. paths.Exists follows links.
			if row.State == Missing && paths.Exists(master) {
				row.State = OrphanMaster
				if tracked {
					row.State = Withheld
				}
			}
			slot := strings.ToValidUTF8(paths.Join(dir, sanitize.Name(name)), "\uFFFD")
			row.Path = &slot
		}
		if row.State.Remedy() != NoRemedy {
			audit.State = issues
		}
		audit.Agents = append(audit.Agents, row)
	}
	return audit
}
