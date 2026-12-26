package cli

import (
	"slices"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skills"
)

func describeSkill(c *Context, name string) error {
	_, r, err := loadAgent(c)
	list := r.Skills
	if err != nil {
		return err
	}
	log := c.Log()
	log.Debugf("Describing skill: %s", name)
	i := slices.IndexFunc(list, func(s model.Skill) bool { return s.Name == name })
	if i < 0 {
		return model.ResourceNotFound("skill", name)
	}
	v := skills.NewView(list[i], "")
	log.Debugf("Found skill: %s", v.Name)
	text := func(s *string) any {
		if s == nil {
			return nil
		}
		return *s
	}
	// The install advisories are left out of the text form.
	return printValue(c, v, []field{{"name", v.Name}, {"enabled", v.Enabled}, {"source_path", text(v.SourcePath)},
		{"canonical_path", text(v.CanonicalPath)}, {"description", text(v.Description)}, {"author", text(v.Author)},
		{"version", text(v.Version)}, {"tools", v.Tools}})
}
