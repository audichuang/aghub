package skill

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/audichuang/aghub/go/internal/paths"
)

func TestDiscoveryPolicy(t *testing.T) {
	entry := func(path string, depth int, name string) Candidate { return Candidate{path, depth, true, &name} }
	x := "x"
	for label, c := range map[string]struct {
		entries []Candidate
		depth   int
		full    bool
		want    []string
	}{
		"case sensitive": {[]Candidate{entry("a/Foo", 2, "Foo"), entry("b/foo", 2, "foo")}, 10, true, []string{"a/Foo", "b/foo"}},
		"max depth":      {[]Candidate{entry("at", 3, "a"), entry("beyond", 4, "b")}, 3, true, []string{"at"}},
		"first seen":     {[]Candidate{entry("first/dup", 2, "dup"), entry("second/dup", 2, "dup")}, 10, true, []string{"first/dup"}},
		"skips":          {[]Candidate{{"no-md", 1, false, &x}, {"no-name", 1, true, nil}, entry("good", 1, "good")}, 10, true, []string{"good"}},
		"root only":      {[]Candidate{entry("", 0, "root"), entry("nested/child", 2, "child")}, 10, false, []string{""}},
		"root and more":  {[]Candidate{entry("", 0, "root"), entry("nested/child", 2, "child")}, 10, true, []string{"", "nested/child"}},
	} {
		if got := DiscoverFromEntries(c.entries, c.depth, c.full); !slices.Equal(got, c.want) {
			t.Error(label, got)
		}
	}
}

func TestScanSkills(t *testing.T) {
	full := ScanOptions{MaxDepth: 5, FullDepth: true, RespectGitignore: true}
	depth := func(n int) ScanOptions { return ScanOptions{MaxDepth: n, FullDepth: true} }
	def := DefaultScanOptions()
	// The tests of scan.rs with their literals, plus ignore-rule cases.
	// dirs: directory -> frontmatter name
	for label, c := range map[string]struct {
		dirs     map[string]string
		extra    map[string]string
		opts     ScanOptions
		priority []string
		want     []string // directories relative to the base, "." for itself
	}{
		"base path is skill": {dirs: map[string]string{".": "root-skill"}, opts: def, want: []string{"."}},
		"base path is skill with full depth": {dirs: map[string]string{".": "root-skill", "nested/nested-skill": "nested-skill"},
			opts: full, want: []string{".", "nested/nested-skill"}},
		"priority first": {dirs: map[string]string{"skills/priority-skill": "priority-skill", "some/deep/path/deep-skill": "deep-skill"},
			opts: def, priority: []string{"skills"}, want: []string{"skills/priority-skill"}},
		"full depth": {dirs: map[string]string{"skills/priority-skill": "priority-skill", "some/deep/path/deep-skill": "deep-skill"},
			opts: full, priority: []string{"skills"}, want: []string{"skills/priority-skill", "some/deep/path/deep-skill"}},
		"multiple priority directories": {dirs: map[string]string{"skills1/skill-from-dir1": "skill-from-dir1", "skills2/skill-from-dir2": "skill-from-dir2"},
			opts: def, priority: []string{"skills1", "skills2"}, want: []string{"skills1/skill-from-dir1", "skills2/skill-from-dir2"}},
		"multiple skills in priority dir": {dirs: map[string]string{"skills/skill-one": "skill-one", "skills/skill-two": "skill-two", "skills/skill-three": "skill-three"},
			opts: def, priority: []string{"skills"}, want: []string{"skills/skill-one", "skills/skill-three", "skills/skill-two"}},
		"found in priority only": {dirs: map[string]string{"priority/priority-only-skill": "priority-only-skill"},
			opts: def, priority: []string{"priority"}, want: []string{"priority/priority-only-skill"}},
		"dedup priority vs recursive": {dirs: map[string]string{"skills/duplicate-name": "duplicate-name", "other/location/duplicate-name": "duplicate-name"},
			opts: full, priority: []string{"skills"}, want: []string{"skills/duplicate-name"}},
		"priority directory not exists": {opts: def, priority: []string{"does-not-exist"}},
		"priority path is file": {extra: map[string]string{"not-a-dir": "I am a file, not a directory"},
			opts: def, priority: []string{"not-a-dir"}},
		"beyond depth":   {dirs: map[string]string{"a/b/c/d/e/f/deep": "d"}, opts: depth(3)},
		"max depth zero": {dirs: map[string]string{"subdir/nested-skill": "nested-skill"}, opts: depth(0)},
		"max depth one": {dirs: map[string]string{"shallow-skill": "shallow-skill", "subdir/nested-skill": "nested-skill"},
			opts: depth(1), want: []string{"shallow-skill"}},
		"nested skill directories": {dirs: map[string]string{"root-level-skill": "root-level-skill", "nested/deep/path/deeply-nested-skill": "deeply-nested-skill"},
			opts: ScanOptions{MaxDepth: 10, FullDepth: true, RespectGitignore: true}, want: []string{"nested/deep/path/deeply-nested-skill", "root-level-skill"}},
		"special characters": {dirs: map[string]string{"special-skill": "skill-with-hyphens-and_underscores"}, opts: full, want: []string{"special-skill"}},
		"unicode":            {dirs: map[string]string{"unicode-skill": "中文技能-ñ-emoji"}, opts: full, want: []string{"unicode-skill"}},
		"gitignore filtering": {dirs: map[string]string{"node_modules/skill1": "ignored-skill", "valid-skill": "valid-skill"},
			extra: map[string]string{".git/HEAD": "", ".gitignore": "node_modules/"}, opts: full, want: []string{"valid-skill"}},
		"respect gitignore false": {dirs: map[string]string{"node_modules/skill1": "normally-ignored-skill"},
			extra: map[string]string{".git/HEAD": "", ".gitignore": "node_modules/"}, opts: depth(5), want: []string{"node_modules/skill1"}},
		"gitignore outside a repo": {dirs: map[string]string{"a": "a"}, extra: map[string]string{".gitignore": "a"}, opts: full, want: []string{"a"}},
		".ignore":                  {dirs: map[string]string{"a": "a"}, extra: map[string]string{".ignore": "a"}, opts: full},
		"negation": {dirs: map[string]string{"x/keep": "k", "x/drop": "d", "y/z/w": "w"},
			extra: map[string]string{".git/HEAD": "", ".gitignore": "x/*\n!x/keep\ny/**/w\n"}, opts: full, want: []string{"x/keep"}},
		"nested rules": {dirs: map[string]string{"p/q": "q", "p/r": "r"},
			extra: map[string]string{".git/info/exclude": "q", "p/.gitignore": "!q\n/r"}, opts: full, want: []string{"p/q"}},
	} {
		t.Run(label, func(t *testing.T) {
			files := map[string]string{}
			for dir, name := range c.dirs {
				files[dir+"/SKILL.md"] = md(name)
			}
			for name, content := range c.extra {
				files[name] = content
			}
			base := tree(t, files)
			var priority, want, got []string
			for _, p := range c.priority {
				priority = append(priority, filepath.Join(base, p))
			}
			for _, w := range c.want {
				want = append(want, w)
			}
			paths, err := ScanSkills(base, c.opts, priority)
			must(t, err)
			for _, p := range paths {
				rel, err := filepath.Rel(base, p)
				must(t, err)
				got = append(got, filepath.ToSlash(rel))
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("got %v want %v", got, want)
			}
		})
	}
}

func TestScanNames(t *testing.T) {
	for content, want := range map[string]*string{
		md("my-skill"): new("my-skill"), md("''"): new(""), md("123"): nil,
		"No frontmatter here": nil, "---\ndescription: no name\n---\n": nil,
	} {
		got := skillName(tree(t, map[string]string{"SKILL.md": content}))
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%q: %v", content, got)
		}
	}
	if skillName(t.TempDir()) != nil {
		t.Error("no SKILL.md")
	}
}

func TestScanErrors(t *testing.T) {
	_, err := ScanSkills("/non/existent/path/12345", DefaultScanOptions(), nil)
	var scan *ScanError
	if !errors.As(err, &scan) || scan.Denied || err.Error() != paths.Native("Path not found: /non/existent/path/12345") {
		t.Error(err)
	}
	if got := (&ScanError{Denied: true, Path: "/p"}).Error(); got != paths.Native("Permission denied: /p") {
		t.Error(got)
	}
	_ = os.PathSeparator
}
