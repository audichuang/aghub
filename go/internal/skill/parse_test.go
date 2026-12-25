package skill

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/paths"
)

func testSkillDir(t *testing.T, name string) string {
	return filepath.Join(tree(t, map[string]string{
		name + "/SKILL.md":            "---\nname: " + name + "\ndescription: A test skill\nlicense: MIT\n---\n\n# Instructions\nDo something useful.\n",
		name + "/scripts/test.sh":     "#!/bin/bash\necho hello",
		name + "/references/guide.md": "# Guide\n",
	}), name)
}

func TestParseSkillMD(t *testing.T) {
	s, err := ParseSkillMD("---\nname: my-skill\ndescription: My description\nlicense: Apache-2.0\nallowed-tools: read,write\n---\n\n# Instructions\nDo this.\n")
	must(t, err)
	if s.Name != "my-skill" || s.Description != "My description" || *s.License != "Apache-2.0" ||
		*s.AllowedTools != "read,write" || s.Content != "# Instructions\nDo this." || s.Version != nil {
		t.Errorf("%+v", s)
	}
}

func TestFrontmatterErrors(t *testing.T) {
	const missingName = "Parse error: Missing required field: name"
	for content, want := range map[string]string{
		"No frontmatter":                                 "Parse error: SKILL.md must start with YAML frontmatter (---)",
		"---\nname: a\n":                                 "Parse error: SKILL.md frontmatter not properly closed with ---",
		"---\n---\n":                                     "Parse error: SKILL.md frontmatter must be a YAML mapping",
		"---\n- a\n---\n":                                "Parse error: SKILL.md frontmatter must be a YAML mapping",
		"---\ndescription: Missing name\n---\n":          missingName,
		"---\nname: 123\ndescription: d\n---\n":          missingName,
		"---\nname: true\ndescription: d\n---\n":         missingName,
		"---\nname: 0x1F\ndescription: d\n---\n":         missingName,
		"---\nname: ~\ndescription: d\n---\n":            missingName,
		"---\nname: -.inf\ndescription: d\n---\n":        missingName,
		"---\nname:\n  - foo\ndescription: d\n---\n":     missingName,
		"---\nname: valid-name\ndescription: 456\n---\n": "Parse error: Missing required field: description",
	} {
		if _, err := ParseSkillMD(content); err == nil || err.Error() != want {
			t.Errorf("%q: %v", content, err)
		}
	}
	for _, content := range []string{
		"---\nname: a\nname: b\ndescription: d\n---\n",
		"---\nname: a\ndescription: d\nm:\n  k: 1\n  k: 2\n---\n",
		"---\nname: [\ndescription: d\n---\n",
		"---\nname: a\ndescription: d\nx: !!int no\n---\n",
		"---\nname: a\ndescription: d\nx: 18446744073709551616\n---\n",
	} {
		if _, err := ParseSkillMD(content); err == nil || !strings.HasPrefix(err.Error(), "Parse error: Invalid YAML in frontmatter: ") {
			t.Errorf("%q: %v", content, err)
		}
	}
}

// serde_yaml types plain scalars by YAML 1.2, not go-yaml's 1.1 leftovers.
func TestScalarTypes(t *testing.T) {
	for _, name := range []string{"yes", "off", "2026-01-02", "007", "1_000", "inf", "nan", "0x1p3", "!!str 5", "'12'", "\"true\""} {
		s, err := ParseSkillMD("---\nname: " + name + "\ndescription: d\n---\n")
		must(t, err)
		want := strings.Trim(strings.TrimPrefix(name, "!!str "), `'"`)
		if s.Name != want {
			t.Errorf("%s: %q", name, s.Name)
		}
	}
	for in, want := range map[string]string{
		"1.0": "1", "1.50": "1.5", "7": "7", "-0": "0", "-0.0": "-0", "0x10": "16", "1e3": "1000", ".inf": "inf", ".nan": "NaN",
		"true": "true", "~": "null", "v2": "v2", "'1.0'": "1.0", "[a, b]": "- a\n- b", "{k: v}": "k: v",
	} {
		s, err := ParseSkillMD("---\nname: n\ndescription: d\nversion: " + in + "\n---\n")
		must(t, err)
		if s.Version == nil || *s.Version != want {
			t.Errorf("version %s: %q", in, *s.Version)
		}
	}
}

func TestParseFormats(t *testing.T) {
	dir := testSkillDir(t, "test-skill")
	s, err := ParseSkillDir(dir)
	must(t, err)
	if s.Name != "test-skill" || *s.License != "MIT" || !reflect.DeepEqual(s.Scripts, []string{"scripts/test.sh"}) ||
		!reflect.DeepEqual(s.References, []string{"references/guide.md"}) || s.Source != (Source{SourceDirectory, dir}) {
		t.Errorf("%+v", s)
	}
	packed := filepath.Join(t.TempDir(), "test-skill.skill")
	must(t, Pack(dir, packed))
	p, err := Parse(packed)
	must(t, err)
	if p.Name != "test-skill" || !reflect.DeepEqual(p.Scripts, s.Scripts) || !reflect.DeepEqual(p.References, s.References) {
		t.Errorf("%+v", p)
	}
	single := filepath.Join(tree(t, map[string]string{"standalone.md": "---\nname: standalone\ndescription: A standalone skill\n---\n"}), "standalone.md")
	m, err := Parse(single)
	must(t, err)
	if m.Name != "standalone" || m.Source.Kind != SourceSkillMD {
		t.Errorf("%+v", m)
	}
	other := filepath.Join(tree(t, map[string]string{"x.txt": ""}), "x.txt")
	empty := t.TempDir()
	for path, want := range map[string]string{
		"/nonexistent-skill": "Skill not found: Path not found: " + paths.Native("/nonexistent-skill"),
		other:                "Invalid format: Cannot determine skill format for: " + other,
		empty:                "SKILL.md not found in " + empty,
	} {
		if _, err := Parse(path); err == nil || err.Error() != want {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestValidate(t *testing.T) {
	valid := func(name string) string {
		return filepath.Join(tree(t, map[string]string{name + "/SKILL.md": "---\nname: " + name + "\ndescription: A test skill\n---\n\n# Instructions\n"}), name)
	}
	dir := valid("auto-test")
	packed := filepath.Join(t.TempDir(), "auto-test.skill")
	must(t, Pack(dir, packed))
	for _, path := range []string{valid("test-skill"), dir, packed} {
		if problems := Validate(path); len(problems) != 0 {
			t.Error(path, problems)
		}
	}
	if got := ValidateSkillDir(t.TempDir()); !slices.Equal(got, []string{"Missing required file: SKILL.md"}) {
		t.Error(got)
	}
	bad := filepath.Join(tree(t, map[string]string{"d/SKILL.md": "---\nname: -A--b_\ndescription: ''\nauthor: x\nversion: 1\n---\n"}), "d")
	want := []string{
		`Unexpected fields in frontmatter: author, version. Only ["name", "description", "license", "allowed-tools", "compatibility"] are allowed.`,
		"Skill name '-A--b_' must be lowercase",
		"Skill name cannot start or end with a hyphen",
		"Skill name cannot contain consecutive hyphens",
		"Skill name '-A--b_' contains invalid characters. Only letters, digits, and hyphens are allowed.",
		"Directory name 'd' must match skill name '-A--b_'",
		"Field 'description' must be a non-empty string",
	}
	if got := ValidateSkillDir(bad); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	s := New("bad name", "A test skill with a bad name")
	if got := validateSkill(&s); !slices.Equal(got, []string{"Skill name 'bad name' contains spaces; use hyphens instead"}) {
		t.Error(got)
	}
	short := New("n", "é")
	if got := validateSkill(&short); !slices.Equal(got, []string{"Skill description 'é' is very short (2 chars); consider adding more detail"}) {
		t.Error(got)
	}
	traversal := Skill{Scripts: []string{"scripts/../../../etc/passwd"}, References: []string{"references/../../etc/shadow"}, Assets: []string{"assets/../secret"}}
	if got := validateStructure(&traversal); len(got) != 3 {
		t.Error(got)
	}
	fine := Skill{Scripts: []string{"scripts/helper.sh"}, References: []string{"references/guide.md"}, Assets: []string{"assets/logo.png"}}
	if got := validateStructure(&fine); len(got) != 0 {
		t.Error(got)
	}
}

func TestSkillPath(t *testing.T) {
	for in, want := range map[string]Path{"": "", "a/b/c": "a/b/c", "skills/music": "skills/music", `skills\music`: "skills/music"} {
		got, err := ParsePath(in)
		must(t, err)
		if got != want || !strings.HasPrefix(got.ResolveUnder("/srv/clone"), "/srv/clone") {
			t.Error(in, got)
		}
	}
	for in, want := range map[string]error{
		"../evil": ErrParentTraversal, "a/../../b": ErrParentTraversal, "skills/../../etc": ErrParentTraversal, "..": ErrParentTraversal,
		`..\..\evil`: ErrParentTraversal, "/etc/passwd": ErrAbsolutePath, "/": ErrAbsolutePath, `C:\Windows\System32`: ErrAbsolutePath,
	} {
		if _, err := ParsePath(in); err != want {
			t.Error(in, err)
		}
	}
	if got := Path("").ResolveUnder("/r"); got != "/r" {
		t.Error(got)
	}
	_ = os.PathSeparator
}
