package skill

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// The unit tests of parser.rs, with their literals.
func TestRustParser(t *testing.T) {
	s, err := ParseSkillMD("---\nname: my-skill\ndescription: My description\nlicense: Apache-2.0\nallowed-tools: read,write\n---\n\n# Instructions\nDo this.\n")
	must(t, err)
	if s.Name != "my-skill" || s.Description != "My description" || s.License == nil || *s.License != "Apache-2.0" ||
		s.AllowedTools == nil || *s.AllowedTools != "read,write" || s.Content != "# Instructions\nDo this." {
		t.Errorf("%+v", s)
	}

	dir := t.TempDir()
	skillDir := filepath.Join(dir, "test-skill")
	put(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: test-skill\ndescription: A test skill\nlicense: MIT\n---\n\n# Instructions\nDo something useful.\n")
	put(t, filepath.Join(skillDir, "scripts", "test.sh"), "#!/bin/bash\necho hello")
	put(t, filepath.Join(skillDir, "references", "guide.md"), "# Guide\n")
	s, err = ParseSkillDir(skillDir)
	must(t, err)
	if s.Name != "test-skill" || s.Description != "A test skill" || s.License == nil || *s.License != "MIT" ||
		len(s.Scripts) != 1 || len(s.References) != 1 {
		t.Errorf("%+v", s)
	}

	file := filepath.Join(dir, "test-skill.skill")
	must(t, Pack(skillDir, file))
	md := filepath.Join(dir, "standalone.md")
	must(t, os.WriteFile(md, []byte("---\nname: standalone\ndescription: A standalone skill\n---\n"), 0o644))
	for path, want := range map[string]string{skillDir: "test-skill", file: "test-skill", md: "standalone"} {
		s, err := Parse(path)
		must(t, err)
		if s.Name != want {
			t.Errorf("%s: %q", path, s.Name)
		}
	}

	for _, content := range []string{
		"---\ndescription: Missing name\n---\n",
		"---\nname: 123\ndescription: A valid description\n---\n",
		"---\nname: true\ndescription: A valid description\n---\n",
		"---\nname:\n  - foo\n  - bar\ndescription: A valid description\n---\n",
		"---\nname: valid-name\ndescription: 456\n---\n",
	} {
		if _, err := ParseSkillMD(content); err == nil {
			t.Errorf("accepted %q", content)
		}
	}
	s, err = ParseSkillMD("---\nname: valid-skill\ndescription: A valid skill\n---\n")
	must(t, err)
	if s.Name != "valid-skill" || s.Description != "A valid skill" {
		t.Errorf("%+v", s)
	}
}

// The remaining unit tests of the crate whose literals the other tests here do
// not carry; each subtest has its Rust test's name.

func TestRustHash(t *testing.T) {
	comparison := func(t *testing.T, dir string) string {
		h, err := ComparisonHash(dir)
		must(t, err)
		return h
	}
	t.Run("comparison_ignores_generated_cache_but_raw_hash_and_collection_keep_it", func(t *testing.T) {
		dir := tree(t, map[string]string{"scripts/run.py": "print('hello')"})
		before := folderHash(t, dir)
		for _, cache := range []string{"run.cpython-312.pyc", "run.cpython-313.opt-1.pyc"} {
			put(t, filepath.Join(dir, "scripts/__pycache__", cache), cache)
		}
		files, err := CollectFiles(dir)
		must(t, err)
		if comparison(t, dir) != before || folderHash(t, dir) == before || len(files) != 3 {
			t.Error("generated cache", files)
		}
		put(t, filepath.Join(dir, "scripts/run.py"), "print('changed')")
		if comparison(t, dir) == before {
			t.Error("a real change must count")
		}
	})
	t.Run("paired_hashes_equal_the_single_purpose_digests", func(t *testing.T) {
		dir := tree(t, map[string]string{"SKILL.md": "skill", "run.py": "print('hi')", "__pycache__/run.cpython-312.pyc": "c",
			"metadata.json": "{}", "__pycache__/orphan.cpython-312.pyc": "o"})
		raw, compared, err := FolderHashes(dir)
		must(t, err)
		if raw != folderHash(t, dir) || compared != comparison(t, dir) || raw == compared {
			t.Error(raw, compared)
		}
		if compared != digest("run.py", "print('hi')", "SKILL.md", "skill") {
			t.Error("comparison covers", compared)
		}
	})
	t.Run("symlinks_are_skipped_not_followed", func(t *testing.T) {
		dir := tree(t, map[string]string{"real.txt": "r"})
		outside := tree(t, map[string]string{"secret": "s"})
		if err := os.Symlink(filepath.Join(dir, "real.txt"), filepath.Join(dir, "link.txt")); err != nil {
			t.Skip("symlinks unavailable: ", err)
		}
		must(t, os.Symlink(outside, filepath.Join(dir, "linkdir")))
		if folderHash(t, dir) != digest("real.txt", "r") {
			t.Error("a symlink was followed")
		}
	})
	// tests/npx_interop.rs
	t.Run("experimental_sync_skip_condition_hash_match", func(t *testing.T) {
		dir := tree(t, map[string]string{"SKILL.md": "content", "lib/x.ts": "export {}"})
		if h := folderHash(t, dir); h != folderHash(t, dir) || h != digest("lib/x.ts", "export {}", "SKILL.md", "content") {
			t.Error(h)
		}
	})
}

func TestRustScan(t *testing.T) {
	full := ScanOptions{MaxDepth: 5, FullDepth: true, RespectGitignore: true}
	scan := func(t *testing.T, base string, opts ScanOptions) []string {
		t.Helper()
		got, err := ScanSkills(base, opts, nil)
		must(t, err)
		return got
	}
	one := func(t *testing.T, got []string, suffix, name string) {
		t.Helper()
		if len(got) != 1 || filepath.Base(got[0]) != suffix {
			t.Fatal(got)
		}
		if n := skillName(got[0]); n == nil || *n != name {
			t.Error(n)
		}
	}
	t.Run("test_respect_gitignore_false", func(t *testing.T) {
		base := tree(t, map[string]string{".git/HEAD": "ref: refs/heads/main\n", ".gitignore": "node_modules/",
			"node_modules/skill1/SKILL.md": "---\nname: normally-ignored-skill\ndescription: Should NOT be ignored\n---\n# Instructions"})
		one(t, scan(t, base, ScanOptions{MaxDepth: 5, FullDepth: true}), "skill1", "normally-ignored-skill")
	})
	t.Run("test_gitignore_filtering", func(t *testing.T) {
		base := tree(t, map[string]string{".git/HEAD": "ref: refs/heads/main\n", ".gitignore": "node_modules/",
			"node_modules/skill1/SKILL.md": "---\nname: ignored-skill\ndescription: Should be ignored\n---", "valid-skill/SKILL.md": md("valid-skill")})
		one(t, scan(t, base, full), "valid-skill", "valid-skill")
	})
	t.Run("test_deduplication_by_name", func(t *testing.T) {
		base := tree(t, map[string]string{"location1/same-name/SKILL.md": md("same-name"), "location2/same-name/SKILL.md": md("same-name")})
		one(t, scan(t, base, full), "same-name", "same-name")
	})
	for name, c := range map[string]struct{ dir, content, want string }{
		"test_scan_base_path_is_skill": {".", "---\nname: root-skill\ndescription: Test skill\n---\n# Instructions", "root-skill"},
		"test_skill_with_special_characters_in_name": {"special-skill",
			"---\nname: skill-with-hyphens-and_underscores\ndescription: Special chars\n---\n# Instructions", "skill-with-hyphens-and_underscores"},
		"test_skill_name_with_unicode": {"unicode-skill", "---\nname: 中文技能-ñ-emoji\ndescription: Unicode name\n---\n# Instructions", "中文技能-ñ-emoji"},
	} {
		t.Run(name, func(t *testing.T) {
			base := tree(t, map[string]string{c.dir + "/SKILL.md": c.content})
			one(t, scan(t, base, full), filepath.Base(filepath.Join(base, c.dir)), c.want)
		})
	}
	for name, c := range map[string]struct {
		dir, content string
		want         *string
	}{
		"test_extract_skill_name_invalid":            {"invalid-skill", "No frontmatter here", nil},
		"test_extract_skill_name_missing_name_field": {"no-name-skill", "---\ndescription: Missing name field\n---\n# Instructions", nil},
		"test_extract_skill_name_non_string_name":    {"non-string-name-skill", "---\nname: 123\ndescription: Non-string name\n---\n# Instructions", nil},
		"test_empty_skill_name_in_frontmatter":       {"empty-name-skill", "---\nname: ''\ndescription: Empty name\n---\n# Instructions", new("")},
	} {
		t.Run(name, func(t *testing.T) {
			got := skillName(filepath.Join(tree(t, map[string]string{c.dir + "/SKILL.md": c.content}), c.dir))
			if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
				t.Error(got)
			}
		})
	}
	t.Run("test_extract_skill_name_missing_skill_md", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "empty-skill")
		must(t, os.Mkdir(dir, 0o755))
		if got := skillName(dir); got != nil {
			t.Error(*got)
		}
	})
	t.Run("test_scan_error_display", func(t *testing.T) {
		for want, e := range map[string]*ScanError{"Path not found: /some/path": {Path: "/some/path"}, "Permission denied: /some/path": {Denied: true, Path: "/some/path"}} {
			if e.Error() != filepath.FromSlash(want) {
				t.Error(e)
			}
		}
	})
	// tests/discovery_policy.rs
	t.Run("policy_respects_max_depth_boundary", func(t *testing.T) {
		got := DiscoverFromEntries([]Candidate{{"at", 3, true, new("at-boundary")}, {"beyond", 4, true, new("beyond-boundary")}}, 3, true)
		if !slices.Equal(got, []string{"at"}) {
			t.Error(got)
		}
	})
	t.Run("scan_and_policy_agree_dedup_and_depth", func(t *testing.T) {
		skill := func(name string) string { return "---\nname: " + name + "\ndescription: test skill\n---\n# Body" }
		base := tree(t, map[string]string{"x1/dup/SKILL.md": skill("dup"), "x2/dup/SKILL.md": skill("dup"), "a/b/c/deep/SKILL.md": skill("deep")})
		one(t, scan(t, base, ScanOptions{MaxDepth: 2, FullDepth: true}), "dup", "dup")
	})
}

func TestRustPackageAndValidator(t *testing.T) {
	const instructions = "\ndescription: A test skill\n---\n\n# Instructions\n"
	t.Run("unpack_refuses_entries_that_extract_to_the_same_path", func(t *testing.T) {
		archive := writeZip(t, "s/SKILL.md", "---\nname: s\ndescription: d\n---\n", "s/assets/x.txt", "first", `s\assets\x.txt`, "second")
		out := filepath.Join(t.TempDir(), "out")
		if err := Unpack(archive, out); err == nil || paths.Exists(filepath.Join(out, "s", "assets", "x.txt")) {
			t.Error(err)
		}
	})
	t.Run("test_pack_and_unpack+test_read_skill_md_from_zip", func(t *testing.T) {
		dir := tree(t, map[string]string{"test-skill/SKILL.md": "---\nname: test-skill" + instructions, "test-skill/scripts/test.sh": "#!/bin/bash\necho hello"})
		file, out := filepath.Join(dir, "test-skill.skill"), filepath.Join(dir, "unpacked")
		must(t, Pack(filepath.Join(dir, "test-skill"), file))
		must(t, Unpack(file, out))
		script, err := os.ReadFile(filepath.Join(out, "test-skill/scripts/test.sh"))
		must(t, err)
		content, err := ReadSkillMD(file)
		must(t, err)
		if string(script) != "#!/bin/bash\necho hello" || !paths.Exists(filepath.Join(out, "test-skill/SKILL.md")) ||
			!strings.Contains(content, "name: test-skill") || !strings.Contains(content, "description: A test skill") {
			t.Errorf("%q %q", script, content)
		}
	})
	t.Run("test_should_exclude", func(t *testing.T) {
		root := tree(t, map[string]string{"test-skill/SKILL.md": "", "test-skill/script.sh": "", "test-skill/.DS_Store": "", "test-skill/test.pyc": ""})
		for _, dir := range []string{"__pycache__", "node_modules"} {
			must(t, os.Mkdir(filepath.Join(root, "test-skill", dir), 0o755))
		}
		out := filepath.Join(t.TempDir(), "o.skill")
		must(t, Pack(filepath.Join(root, "test-skill"), out))
		if got := entryNames(t, out); !slices.Equal(got, []string{"test-skill/SKILL.md", "test-skill/script.sh"}) {
			t.Error(got)
		}
	})
	t.Run("test_validate_skill_dir_missing_skill_md", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "empty-skill")
		must(t, os.Mkdir(dir, 0o755))
		if got := ValidateSkillDir(dir); !slices.Equal(got, []string{"Missing required file: SKILL.md"}) {
			t.Error(got)
		}
	})
	t.Run("test_validate_skill_file", func(t *testing.T) {
		dir := tree(t, map[string]string{"packaged-skill/SKILL.md": "---\nname: packaged-skill" + instructions})
		file := filepath.Join(dir, "packaged-skill.skill")
		must(t, Pack(filepath.Join(dir, "packaged-skill"), file))
		if got := Validate(file); len(got) != 0 {
			t.Error(got)
		}
	})
	t.Run("test_valid_resource_paths_accepted", func(t *testing.T) {
		s := Skill{Scripts: []string{"scripts/helper.sh", "scripts/install.sh"}, References: []string{"references/guide.md"}, Assets: []string{"assets/logo.png"}}
		if got := validateStructure(&s); len(got) != 0 {
			t.Error(got)
		}
	})
	// Newer than Go's unicode tables, so a letter or a cased letter only by ours.
	t.Run("unicode 18 names", func(t *testing.T) {
		for name, want := range map[string][]string{"\U000105C0": nil, "\u1C89": {"Skill name '\u1C89' must be lowercase"}} {
			dir := filepath.Join(tree(t, map[string]string{name + "/SKILL.md": "---\nname: " + name + instructions}), name)
			if got := Validate(dir); !slices.Equal(got, want) {
				t.Errorf("%q: %q, want %q", name, got, want)
			}
		}
	})
}

func TestRustInstallAndSkillPath(t *testing.T) {
	t.Run("fetched_skills_are_found_whatever_ignore_files_say", func(t *testing.T) {
		skill := func(name string) string { return "---\nname: " + name + "\ndescription: d\n---\n" }
		outer := tree(t, map[string]string{".git/HEAD": "ref: refs/heads/main\n", ".gitignore": "fetched/\n", "fetched/.gitignore": "skills/forced/\n",
			"fetched/skills/a/SKILL.md": skill("a"), "fetched/skills/forced/SKILL.md": skill("forced")})
		found, err := DiscoverRepoSkills(filepath.Join(outer, "fetched"), nil, true)
		must(t, err)
		var names []string
		for _, s := range found {
			names = append(names, s.Name)
		}
		if slices.Sort(names); !slices.Equal(names, []string{"a", "forced"}) {
			t.Error(names)
		}
	})
	t.Run("recordable_source_url_keeps_every_remote_url_and_drops_local", func(t *testing.T) {
		source := tree(t, map[string]string{"SKILL.md": "name: t\n"})
		for _, c := range []struct {
			kind, url string
			want      *string
		}{{"github", "https://github.com/o/r.git", new("https://github.com/o/r.git")}, {"github", " ", nil}, {"local", "file:///tmp/x", nil}} {
			project := t.TempDir()
			_, err := WriteInstallLock(lock.Project(project), "t", LockSource{Source: "o/r", SourceType: c.kind, SourceURL: c.url}, nil, source, nil)
			must(t, err)
			got := lock.ReadLocal(project).Skills["t"].SourceURL
			if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
				t.Error(c.kind, c.url, got)
			}
		}
	})
	t.Run("accepts_normal_subfolder+accepts_empty_root_path+normalizes_backslashes_to_posix", func(t *testing.T) {
		for in, want := range map[string]string{"skills/music": "/srv/clone/skills/music", "": "/srv/clone", `skills\music`: "/srv/clone/skills/music"} {
			p, err := ParsePath(in)
			must(t, err)
			if got := filepath.ToSlash(p.ResolveUnder("/srv/clone")); got != want {
				t.Errorf("%q: %q", in, got)
			}
		}
	})
}

// How the ignore crate reads a file: a BOM is dropped, and the first line that
// is not UTF-8 ends it. A linked worktree uses the shared info/exclude.
func TestIgnoreFiles(t *testing.T) {
	for name, c := range map[string]struct {
		extra map[string]string
		want  []string
	}{
		"BOM":           {map[string]string{".git/HEAD": "", ".gitignore": "\ufeffskipme/\n"}, []string{"keep"}},
		"BOM in line 2": {map[string]string{".git/HEAD": "", ".gitignore": "\n\ufeffskipme/\n"}, []string{"keep", "skipme"}},
		"not UTF-8":     {map[string]string{".git/HEAD": "", ".gitignore": "\xff\nskipme/\n"}, []string{"keep", "skipme"}},
		"UTF-8 before":  {map[string]string{".git/HEAD": "", ".gitignore": "skipme/\r\n\xff\nkeep/\n"}, []string{"keep"}},
		"jj repository": {map[string]string{".jj/x": "", ".gitignore": "skipme/"}, []string{"keep"}},
		"linked worktree": {map[string]string{".git": "gitdir: MAIN/worktrees/w\n", "MAIN/worktrees/w/commondir": "../..\n", "MAIN/info/exclude": "skipme/\n"},
			[]string{"keep"}},
	} {
		t.Run(name, func(t *testing.T) {
			base := tree(t, map[string]string{"skipme/SKILL.md": md("skipme"), "keep/SKILL.md": md("keep")})
			for file, content := range c.extra {
				put(t, filepath.Join(base, file), strings.ReplaceAll(content, "MAIN", base+"/MAIN"))
			}
			paths, err := ScanSkills(base, DefaultScanOptions(), nil)
			must(t, err)
			var got []string
			for _, p := range paths {
				got = append(got, filepath.Base(p))
			}
			if slices.Sort(got); !slices.Equal(got, c.want) {
				t.Errorf("%v, want %v", got, c.want)
			}
		})
	}
}
