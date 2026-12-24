package skill

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/audichuang/aghub/go/internal/skill/unidata"
)

// Validate detects the format of path and returns the problems found; none
// means valid.
func Validate(path string) []string {
	if !exists(path) {
		return []string{"Path not found: " + path}
	}
	lower := unidata.Lower(lossy(path))
	switch {
	case isDir(path):
		return ValidateSkillDir(path)
	case strings.HasSuffix(lower, ".skill") || strings.HasSuffix(lower, ".zip"):
		return ValidateSkillFile(path)
	case strings.HasSuffix(lower, ".md"):
		content, _ := readText(path)
		s, err := ParseSkillMD(content)
		if err != nil {
			return []string{err.Error()}
		}
		return validateSkill(&s)
	}
	return []string{"Cannot determine skill format for: " + path}
}

// ValidateSkillFile validates a .skill or .zip package.
func ValidateSkillFile(path string) []string {
	if !exists(path) {
		return []string{"File not found: " + path}
	}
	s, err := ParseSkillFile(path)
	if err != nil {
		return []string{err.Error()}
	}
	return validateSkill(&s)
}

// ValidateSkillDir applies the Agent Skills spec and checks resource paths.
func ValidateSkillDir(path string) []string {
	problems := validateSpec(path)
	if s, err := ParseSkillDir(path); err == nil {
		problems = append(problems, validateStructure(&s)...)
	}
	return problems
}

var allowedFields = []string{"name", "description", "license", "allowed-tools", "compatibility"}

// validateSpec is the skills-ref validator.
func validateSpec(dir string) []string {
	if !exists(dir) {
		return []string{"Path does not exist: " + dir}
	}
	if !isDir(dir) {
		return []string{"Not a directory: " + dir}
	}
	md := findSkillMD(dir)
	if md == "" {
		return []string{"Missing required file: SKILL.md"}
	}
	content, err := readText(md)
	if err != nil {
		var readErr *Error
		errors.As(err, &readErr)
		return []string{"Failed to read SKILL.md: " + readErr.Detail}
	}
	f, _, err := ParseFrontmatter(content)
	if err != nil {
		return []string{err.Error()}
	}
	var problems, extra []string
	for _, key := range f.Keys {
		if !slices.Contains(allowedFields, key) {
			extra = append(extra, key)
		}
	}
	if len(extra) > 0 {
		problems = append(problems, "Unexpected fields in frontmatter: "+strings.Join(extra, ", ")+
			`. Only ["`+strings.Join(allowedFields, `", "`)+`"] are allowed.`)
	}
	if name, ok := f.String("name"); ok {
		problems = append(problems, validateName(name, dir)...)
	} else {
		problems = append(problems, "Missing required field in frontmatter: name")
	}
	if description, ok := f.String("description"); !ok {
		problems = append(problems, "Missing required field in frontmatter: description")
	} else if description == "" {
		problems = append(problems, "Field 'description' must be a non-empty string")
	} else if len(description) > 1024 {
		problems = append(problems, fmt.Sprintf("Description exceeds 1024 character limit (%d chars)", len(description)))
	}
	if c, ok := f.String("compatibility"); ok && len(c) > 500 {
		problems = append(problems, fmt.Sprintf("Compatibility exceeds 500 character limit (%d chars)", len(c)))
	}
	return problems
}

func validateName(name, dir string) []string {
	if name == "" {
		return []string{"Field 'name' must be a non-empty string"}
	}
	name = unidata.NFKC(strings.TrimSpace(name))
	var problems []string
	if len(name) > 64 {
		problems = append(problems, fmt.Sprintf("Skill name '%s' exceeds 64 character limit (%d chars)", name, len(name)))
	}
	if name != unidata.Lower(name) {
		problems = append(problems, "Skill name '"+name+"' must be lowercase")
	}
	if strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") {
		problems = append(problems, "Skill name cannot start or end with a hyphen")
	}
	if strings.Contains(name, "--") {
		problems = append(problems, "Skill name cannot contain consecutive hyphens")
	}
	// Rust's char::is_alphanumeric: Alphabetic or a number.
	invalid := func(r rune) bool {
		return r != '-' && !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.Is(unicode.Other_Alphabetic, r)
	}
	if strings.IndexFunc(name, invalid) >= 0 {
		problems = append(problems, "Skill name '"+name+"' contains invalid characters. Only letters, digits, and hyphens are allowed.")
	}
	base := lossy(fileName(dir))
	if unidata.NFKC(base) != name {
		problems = append(problems, "Directory name '"+base+"' must match skill name '"+name+"'")
	}
	return problems
}

func validateSkill(s *Skill) []string {
	var problems []string
	if strings.TrimSpace(s.Name) == "" {
		problems = append(problems, "Skill name cannot be empty")
	}
	if strings.Contains(s.Name, " ") {
		problems = append(problems, "Skill name '"+s.Name+"' contains spaces; use hyphens instead")
	}
	if strings.TrimSpace(s.Description) == "" {
		problems = append(problems, "Skill description cannot be empty")
	}
	if len(s.Description) < 10 {
		problems = append(problems, fmt.Sprintf("Skill description '%s' is very short (%d chars); consider adding more detail",
			s.Description, len(s.Description)))
	}
	return problems
}

func validateStructure(s *Skill) []string {
	var problems []string
	for _, group := range []struct {
		kind  string
		paths []string
	}{{"script", s.Scripts}, {"reference", s.References}, {"asset", s.Assets}} {
		for _, p := range group.paths {
			if strings.Contains(p, "..") {
				problems = append(problems, "Invalid "+group.kind+" path (contains '..'): "+p)
			}
		}
	}
	return problems
}
