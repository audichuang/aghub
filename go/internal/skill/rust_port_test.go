package skill

import (
	"os"
	"path/filepath"
	"testing"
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
