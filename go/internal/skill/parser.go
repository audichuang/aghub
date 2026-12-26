package skill

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/unidata"
)

// ParseSkillMD parses the content of a SKILL.md.
func ParseSkillMD(content string) (Skill, error) {
	f, body, err := ParseFrontmatter(content)
	if err != nil {
		return Skill{}, failf(ErrParse, "%s", err)
	}
	name, ok := f.String("name")
	if !ok {
		return Skill{}, failf(ErrParse, "Missing required field: name")
	}
	description, ok := f.String("description")
	if !ok {
		return Skill{}, failf(ErrParse, "Missing required field: description")
	}
	s := Skill{
		Name:          name,
		Description:   description,
		License:       f.optional("license"),
		Compatibility: f.optional("compatibility"),
		AllowedTools:  f.optional("allowed-tools"),
		Author:        f.optional("author"),
		Content:       body,
	}
	if n, ok := f.Values["version"]; ok {
		v := versionString(n)
		s.Version = &v
	}
	return s, nil
}

// findSkillMD prefers SKILL.md and accepts skill.md; "" if neither exists.
func findSkillMD(dir string) string {
	for _, name := range []string{"SKILL.md", "skill.md"} {
		if path := join(dir, name); paths.Exists(path) {
			return path
		}
	}
	return ""
}

func readText(path string) (string, error) {
	text, err := paths.ReadText(path)
	switch {
	case errors.Is(err, paths.ErrNotUTF8):
		return "", failf(ErrIO, "%s", err)
	case err != nil:
		return "", ioError(err)
	}
	return text, nil
}

// ParseSkillDir parses a skill directory, listing its resource files.
func ParseSkillDir(path string) (Skill, error) {
	if !paths.Exists(path) {
		return Skill{}, failf(ErrNotFound, "Skill directory not found: %s", paths.Native(path))
	}
	if !paths.IsDir(path) {
		return Skill{}, failf(ErrInvalidFormat, "Not a directory: %s", paths.Native(path))
	}
	md := findSkillMD(path)
	if md == "" {
		return Skill{}, &Error{Kind: ErrMissingSkillMD, Detail: path}
	}
	content, err := readText(md)
	if err != nil {
		return Skill{}, err
	}
	s, err := ParseSkillMD(content)
	if err != nil {
		return Skill{}, err
	}
	s.Source = Source{SourceDirectory, path}
	for _, sub := range []struct {
		name string
		out  *[]string
	}{{"scripts", &s.Scripts}, {"references", &s.References}, {"assets", &s.Assets}} {
		entries, _ := readDir(join(path, sub.name))
		for _, e := range entries {
			if e.Type().IsRegular() {
				*sub.out = append(*sub.out, sub.name+"/"+lossy(e.Name()))
			}
		}
	}
	return s, nil
}

// Parse detects the format of path: a skill directory, a .skill/.zip package or
// a single markdown file.
func Parse(path string) (Skill, error) {
	if !paths.Exists(path) {
		return Skill{}, failf(ErrNotFound, "Path not found: %s", paths.Native(path))
	}
	lower := unidata.Lower(lossy(path))
	switch {
	case paths.IsDir(path):
		return ParseSkillDir(path)
	case strings.HasSuffix(lower, ".skill") || strings.HasSuffix(lower, ".zip"):
		return ParseSkillFile(path)
	case strings.HasSuffix(lower, ".md") || filepath.Base(path) == "SKILL.md":
		content, err := readText(path)
		if err != nil {
			return Skill{}, err
		}
		s, err := ParseSkillMD(content)
		if err != nil {
			return Skill{}, err
		}
		s.Source = Source{SourceSkillMD, path}
		return s, nil
	}
	return Skill{}, failf(ErrInvalidFormat, "Cannot determine skill format for: %s", paths.Native(path))
}
