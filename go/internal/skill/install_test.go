package skill

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// Ignore files must not hide a committed skill.
func TestDiscoverIgnoresIgnoreFiles(t *testing.T) {
	outer := tree(t, map[string]string{
		".git/HEAD": "", ".gitignore": "fetched/\n",
		"fetched/.gitignore":             "skills/forced/\n",
		"fetched/skills/a/SKILL.md":      md("a"),
		"fetched/skills/forced/SKILL.md": md("forced"),
	})
	found, err := DiscoverRepoSkills(filepath.Join(outer, "fetched"), nil, true)
	must(t, err)
	var names []string
	for _, s := range found {
		names = append(names, s.Name+" "+s.RelativeDir)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"a skills/a", "forced skills/forced"}) {
		t.Error(names)
	}
	rootSkill, err := DiscoverRepoSkills(tree(t, map[string]string{"SKILL.md": md("r")}), nil, false)
	must(t, err)
	if len(rootSkill) != 1 || rootSkill[0].RelativeDir != "" {
		t.Error(rootSkill)
	}
	_, err = DiscoverRepoSkills("/nonexistent-x", nil, false)
	if err == nil || err.Error() != "Failed to scan repository for skills: PathNotFound("+jsonc.Quote(paths.Native("/nonexistent-x"))+")" {
		t.Error(err)
	}
	// The path is quoted as Rust's Debug does, not as Go's %q.
	_, err = DiscoverRepoSkills("/no\x1b\u200b", nil, false)
	if err == nil || err.Error() != `Failed to scan repository for skills: PathNotFound("`+strings.ReplaceAll(paths.Native("/"), "\\", "\\\\")+`no\u{1b}\u{200b}")` {
		t.Error(err)
	}
}

func TestSelectRepoSkills(t *testing.T) {
	name := func(s string) string { return s }
	catalog := []string{"Alpha", "Beta"}
	if _, err := SelectRepoSkills(nil, nil, false, name); !errors.Is(err, ErrNoSkillsFound) {
		t.Error(err)
	}
	for _, c := range []struct {
		requested []string
		all       bool
		want      []string
	}{{[]string{"missing"}, true, catalog}, {nil, false, catalog}, {[]string{"bEtA"}, false, []string{"Beta"}}} {
		got, err := SelectRepoSkills(catalog, c.requested, c.all, name)
		must(t, err)
		if !slices.Equal(got, c.want) {
			t.Error(c.requested, got)
		}
	}
	_, err := SelectRepoSkills(catalog, []string{"missing"}, false, name)
	if err == nil || err.Error() != "Requested skills not found: missing. Available skills: Alpha, Beta" {
		t.Error(err)
	}
	if LockSkillFilePath("") != "SKILL.md" || LockSkillFilePath("skills/test-skill") != "skills/test-skill/SKILL.md" {
		t.Error("LockSkillFilePath")
	}
}

func TestInstallLockWriters(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	source := tree(t, map[string]string{"SKILL.md": "name: t\n"})
	project := t.TempDir()
	ref, commit := "main", "deadbeefcafef00d"
	from := LockSource{Source: "owner/repo", SourceType: "github", SourceURL: "https://github.com/owner/repo.git", Ref: &ref}
	path := LockSkillFilePath("skills/my-skill")
	_, err := WriteInstallLock(lock.Global, "t", from, &path, source, &commit)
	must(t, err)
	_, err = WriteInstallLock(lock.Project(project), "t", from, &path, source, &commit)
	must(t, err)
	hash := folderHash(t, source)

	global := lock.ReadGlobal().Skills["t"]
	if *global.RefCommit != commit || *global.ContentHash != hash || global.SkillFolderHash != "" {
		t.Errorf("%+v", global)
	}
	local := lock.ReadLocal(project).Skills["t"]
	if *local.RefCommit != commit || local.ComputedHash != hash || *local.SkillPath != "skills/my-skill/SKILL.md" ||
		*local.SourceURL != from.SourceURL {
		t.Errorf("%+v", local)
	}
	for kind, url := range map[string]string{"github": " ", "Local": "file:///tmp/x"} {
		_, err := WriteInstallLock(lock.Project(project), kind, LockSource{Source: "o/r", SourceType: kind, SourceURL: url}, nil, source, nil)
		must(t, err)
		if got := lock.ReadLocal(project).Skills[kind].SourceURL; got != nil {
			t.Error(kind, *got)
		}
	}
}
