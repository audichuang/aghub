package logic

// lib/source-skill-selection.ts, the rest of it: toggling is ToggleAgentGroup
// and ToggleSelection.

import (
	"slices"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// AllSkillPaths is what "select all" selects.
func AllSkillPaths(skills []api.SourceSkillDiff) []string {
	return mapped(skills, func(s api.SourceSkillDiff) string { return s.SkillPath })
}

// SelectedSkills keeps the order of skills and drops paths no longer listed.
func SelectedSkills(skills []api.SourceSkillDiff, selected []string) []api.SourceSkillDiff {
	return filter(skills, func(s api.SourceSkillDiff) bool { return slices.Contains(selected, s.SkillPath) })
}
