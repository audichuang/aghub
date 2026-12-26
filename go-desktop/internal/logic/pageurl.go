package logic

// lib/skills-page-url.ts: what the skills page shows, as one string each.

import (
	"slices"
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// PageScope is the scope parameter; a project not (or no longer) known has a nil
// path.
type PageScope struct {
	Scope       string  `json:"scope"`
	ProjectPath *string `json:"projectPath,omitzero"`
}

func ParseScopeParam(raw string, known []string) PageScope {
	path, ok := strings.CutPrefix(raw, "project:")
	if !ok || path == "" {
		return PageScope{Scope: "global"}
	}
	scope := PageScope{Scope: "project"}
	if slices.Contains(known, path) {
		scope.ProjectPath = &path
	}
	return scope
}

func SerializeScopeParam(scope, projectPath string) string {
	if scope == "project" && projectPath != "" {
		return "project:" + projectPath
	}
	return "global"
}

// Selection is the skill or the source that is open, never both.
type Selection struct {
	Skill  *string `json:"skill"`
	Source *string `json:"source"`
}

func SelectSkill(name string) Selection   { return Selection{Skill: &name} }
func SelectSource(value string) Selection { return Selection{Source: &value} }
func ClearSelection() Selection           { return Selection{} }

// ResolveSourceRow finds the row a source parameter names: by URL, else by an id
// only one row has.
func ResolveSourceRow(rows []api.SourceSummaryResponse, value string) *api.SourceSummaryResponse {
	if value == "" {
		return nil
	}
	if i := slices.IndexFunc(rows, func(r api.SourceSummaryResponse) bool { return r.SourceURL == value }); i >= 0 {
		return &rows[i]
	}
	byID := filter(rows, func(r api.SourceSummaryResponse) bool { return r.Source == value })
	if len(byID) == 1 {
		return &byID[0]
	}
	return nil
}
