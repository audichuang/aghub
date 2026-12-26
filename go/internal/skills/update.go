package skills

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/atomicfile"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/serdeyaml"
	"github.com/audichuang/aghub/go/internal/skill"
)

// Patch is what an update changes; nil keeps the current value. Tools that are
// empty or blank clear the list. Enabled is answered but never stored.
type Patch struct {
	Name, Description, Author, Version, Content *string
	Tools                                       *[]string
	Enabled                                     *bool
}

func (p Patch) apply(s model.Skill) model.Skill {
	if p.Name != nil {
		s.Name = *p.Name
	}
	if p.Content != nil {
		s.Content = p.Content
	}
	if p.Enabled != nil {
		s.Enabled = *p.Enabled
	}
	if p.Description != nil {
		s.Description = p.Description
	}
	if p.Author != nil {
		s.Author = p.Author
	}
	if p.Version != nil {
		s.Version = p.Version
	}
	if p.Tools != nil {
		s.Tools = []string{}
		for _, tool := range *p.Tools {
			if tool = strings.TrimSpace(tool); tool != "" {
				s.Tools = append(s.Tools, tool)
			}
		}
	}
	return s
}

// Update rewrites the SKILL.md of current, a skill agent loaded, and returns it
// patched, its paths as before the write. A new name moves the folder or file
// that carries the old one.
func (m Mutation) Update(agent model.AgentType, current model.Skill, patch Patch, roots PluginRoots) (model.Skill, error) {
	var none model.Skill
	next := patch.apply(current)
	recorded := current.CanonicalPath
	if recorded == nil {
		recorded = current.SourcePath
	}
	if recorded == nil {
		return none, model.InvalidConfig("Agent does not support persistent skill updates or source missing")
	}
	path := *recorded
	// Read before the guard: listing plugins may run `claude`.
	if err := RefuseOwned(roots(), skillSourceRoot(path), current.Name, "update"); err != nil {
		return none, err
	}
	held, err := m.guard("update skill")
	if err != nil {
		return none, err
	}
	defer held.Release()
	if current.CanonicalPath != nil && m.Scope.ProjectRoot != "" && isLink(paths.Join(m.Scope.ProjectRoot, ".aghub")) {
		return none, model.IOError(errLinkedStore)
	}
	m.Log.Debugf("updating skill '%s' -> '%s' for agent '%s'", current.Name, next.Name, agent)

	var body *string
	parsed, err := skill.Parse(path)
	var failure *skill.Error
	switch {
	case err == nil:
		body = &parsed.Content
	case !errors.As(err, &failure) || failure.Kind != skill.ErrNotFound:
		return none, model.InvalidConfig("Failed to parse existing skill '" + paths.Native(path) + "': " + err.Error())
	}
	// Read before a rename moves the file.
	preserved := preservedFrontmatter(path)
	// failed undoes the lock entry's move: until SKILL.md is written the skill
	// still has its old name, wherever the files are.
	failed := func() {}
	edited, moved, before := false, false, ""
	if next.Name != current.Name {
		// Before the files: a lock that cannot be written stops the rename untouched.
		edited, before = m.editsBeforeRename(current.Name, paths.Parent(path))
		edited = edited || !renameOnly(current, next, body)
		undo, err := m.carryLock(path, current.Name, next.Name, edited)
		if err != nil {
			return none, err
		}
		if moved = undo != nil; moved {
			failed = undo
		}
		if path, err = m.renameFiles(path, current, next.Name); err != nil {
			failed()
			return none, err
		}
	}
	content := formatSkill(next, body, preserved)
	if parent := paths.Parent(path); parent != "" {
		if err := paths.MkdirAll(parent); err != nil {
			failed()
			return none, ioFailure(err)
		}
	}
	if err := atomicfile.WriteFile(path, []byte(content), 0o666); err != nil {
		failed()
		return none, ioFailure(err)
	}
	if moved && !edited {
		hash, _ := lockedHash(next.Name, m.Scope)
		if installed := installedHash(paths.Parent(path)); hash != "" && installed != "" {
			m.recordInstalledHash(next.Name, hash, strings.TrimSpace(installed+" "+before))
		}
	}
	return next, nil
}

// renameOnly reports that next has only another name. A client may send every
// field, changed or not; body is what the file holds now.
func renameOnly(current, next model.Skill, body *string) bool {
	same := func(a, b *string) bool { return *cmp.Or(a, new(string)) == *cmp.Or(b, new(string)) }
	return same(current.Description, next.Description) && same(current.Author, next.Author) && same(current.Version, next.Version) &&
		slices.Equal(current.Tools, next.Tools) && (next.Content == nil || same(next.Content, current.Content) || same(next.Content, body))
}

// The frontmatter keys model.Skill owns; every other key is the author's and is
// carried through a rewrite.
var modeled = []string{"name", "description", "author", "version", "allowed-tools"}

func preservedFrontmatter(path string) map[string]*serdeyaml.Node {
	text, err := paths.ReadFile(path)
	if err != nil {
		return nil
	}
	front, _, err := skill.ParseFrontmatter(string(text))
	if err != nil {
		return nil
	}
	for _, key := range modeled {
		delete(front.Values, key)
	}
	return front.Values
}

// marshalSorted writes a frontmatter map as serde_yaml writes a BTreeMap.
func marshalSorted(values map[string]*serdeyaml.Node) (string, error) {
	mapping := serdeyaml.NewMapping()
	for _, key := range slices.Sorted(maps.Keys(values)) {
		serdeyaml.Set(mapping, key, values[key])
	}
	return serdeyaml.Marshal(mapping)
}

// formatSkill is the SKILL.md of s: its frontmatter over preserved, then its own
// body, else the existing one, else a heading.
func formatSkill(s model.Skill, existing *string, preserved map[string]*serdeyaml.Node) string {
	values := map[string]*serdeyaml.Node{}
	maps.Copy(values, preserved)
	description := ""
	if s.Description != nil {
		description = strings.ReplaceAll(*s.Description, "\n", " ")
	}
	values["name"] = serdeyaml.String(s.Name)
	values["description"] = serdeyaml.String(description)
	if s.Author != nil {
		values["author"] = serdeyaml.String(*s.Author)
	}
	if s.Version != nil {
		values["version"] = serdeyaml.String(*s.Version)
	}
	if len(s.Tools) > 0 {
		values["allowed-tools"] = serdeyaml.String(strings.Join(s.Tools, ","))
	}
	// serde_yaml's unwrap_or_default: a value it reads but cannot write empties
	// the whole frontmatter. Matched, though it loses the author's keys.
	yaml, _ := marshalSorted(values)
	body := "\n# " + s.Name + "\n\n"
	if s.Content != nil {
		body = *s.Content
	} else if existing != nil {
		body = *existing
	}
	return "---\n" + yaml + "---\n" + body
}
