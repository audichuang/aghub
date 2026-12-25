package skills

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/serdeyaml"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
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
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home := paths.Home(); home != "" {
			path = paths.Join(home, rest)
		}
	}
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
		return none, model.InvalidConfig("Failed to parse existing skill '" + path + "': " + err.Error())
	}
	// Read before a rename moves the file.
	preserved := preservedFrontmatter(path)
	// failed undoes the lock entry's move: until SKILL.md is written the skill
	// still has its old name, wherever the files are.
	failed := func() {}
	if next.Name != current.Name {
		// Before the files: a lock that cannot be written stops the rename untouched.
		undo, err := m.carryLock(path, current.Name, next.Name)
		if err != nil {
			return none, err
		}
		moved, err := m.renameFiles(path, current, next.Name)
		if err != nil {
			undo()
			return none, err
		}
		failed, path = undo, moved
	}
	content := formatSkill(next, body, preserved)
	if parent, _ := splitLeaf(path); parent != "" {
		if err := lock.MkdirAll(parent); err != nil {
			failed()
			return none, ioFailure(err)
		}
	}
	if err := replaceFile(path, []byte(content)); err != nil {
		failed()
		return none, ioFailure(err)
	}
	return next, nil
}

// replaceFile is std::fs::write without its window of a truncated file: the new
// text is renamed over the old, keeping its metadata, and a link stays a link.
func replaceFile(path string, content []byte) error {
	target, err := canonical(path)
	if err != nil {
		return os.WriteFile(path, content, 0o666)
	}
	// Refuse what an in-place write would refuse, a read-only file for one.
	file, err := os.OpenFile(target, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	file.Close()
	// A rename would leave the other names of a hard-linked file on the old text.
	if !hardLinked(target) {
		// A folder that takes no new file, or an owner this user cannot give,
		// still lets Rust write the file.
		if err = swapIn(target, content); !errors.Is(err, fs.ErrPermission) {
			return err
		}
	}
	return writeInPlace(target, content)
}

// swapIn renames a copy of target holding content over it.
func swapIn(target string, content []byte) error {
	dir, _ := splitLeaf(target)
	reserved, err := os.CreateTemp(dir, ".lock.*")
	if err != nil {
		return err
	}
	tmp := reserved.Name()
	defer os.Remove(tmp) // gone already after the rename
	reserved.Close()
	// Only a missing target can be cloned with everything it carries.
	if err := os.Remove(tmp); err != nil {
		return err
	}
	if err := copyFile(target, tmp); err != nil {
		return err
	}
	// A refusal sends the caller to the in-place write: the owner must not change.
	if err := copyOwner(target, tmp); err != nil {
		return err
	}
	copyXattrs(target, tmp)
	if err := overwrite(tmp, content); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

// writeInPlace keeps the old text in a file beside target until the new one is
// on disk, and puts it back when the write fails.
func writeInPlace(target string, content []byte) error {
	old, err := os.ReadFile(target)
	if err != nil {
		return err
	}
	dir, _ := splitLeaf(target)
	var backup string
	switch saved, err := os.CreateTemp(dir, ".lock.*"); {
	case err == nil:
		backup = saved.Name()
		saved.Close()
		if err := overwrite(backup, old); err != nil {
			os.Remove(backup)
			return err
		}
	case !errors.Is(err, fs.ErrPermission):
		return err
	}
	if err := overwrite(target, content); err != nil {
		if overwrite(target, old) != nil && backup != "" {
			return fmt.Errorf("%w; the previous content is kept in %s", err, backup)
		}
		os.Remove(backup)
		return err
	}
	os.Remove(backup)
	return nil
}

// overwrite replaces the content of an existing file and waits for the disk.
func overwrite(path string, content []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(content); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	return file.Close()
}

// The frontmatter keys model.Skill owns; every other key is the author's and is
// carried through a rewrite.
var modeled = []string{"name", "description", "author", "version", "allowed-tools"}

func preservedFrontmatter(path string) map[string]*serdeyaml.Node {
	text, err := os.ReadFile(path)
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
