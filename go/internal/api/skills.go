package api

import (
	"slices"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skills"
)

func init() {
	handle("GET /agents/all/skills", allSkills)
	handle("GET /agents/{agent}/skills", listSkills)
	handle("POST /agents/{agent}/skills", createSkill)
	handle("POST /agents/{agent}/skills/import", importSkill)
	handle("GET /agents/{agent}/skills/{name}", getSkill)
	handle("PUT /agents/{agent}/skills/{name}", updateSkill)
	handle("DELETE /agents/{agent}/skills/{name}", deleteSkill)
	handle("POST /agents/{agent}/skills/{name}/enable", toggleSkill(true))
	handle("POST /agents/{agent}/skills/{name}/disable", toggleSkill(false))
	handle("GET /skills/usage", skillUsage)
	handle("GET /skills/withheld", withheldSkills)
	handle("GET /skills/health", skillsHealth)
	handle("GET /skills/{name}/holders", skillHolders)
}

var (
	createSkillType = object("CreateSkillRequest", field("name", jsonString), field("description", optString),
		field("author", optString), field("version", optString), field("content", optString), field("tools", optStrings))
	updateSkillType = object("UpdateSkillRequest", field("name", optString), field("description", optString),
		field("author", optString), field("version", optString), field("content", optString), field("tools", optStrings),
		field("enabled", optBool))
	// name has a serde default, so a list may stop before it.
	importSkillType = &jsonc.Type{Kind: jsonc.Struct, Name: "ImportSkillRequest",
		Fields: []jsonc.Field{field("path", jsonString), field("name", optString)}}
)

func (r *request) skillEnv() manage.SkillEnv { return manage.SkillEnv{Log: r.server.log} }

// skillScope is the request's scope, refused when the agent holds no skills
// there.
func (r *request) skillScope() (scope, error) {
	s, err := r.scope()
	if err != nil {
		return s, err
	}
	d := agents.Get(r.agent)
	global, project := d.GlobalSkills != nil, d.ProjectSkills != nil
	switch kind := s.kind(); {
	case kind == model.GlobalOnly && global, kind == model.ProjectOnly && project, kind == model.Both && (global || project):
		return s.forMCP(), nil
	default:
		return s, unsupported("Agent '" + string(r.agent) + "' does not support skills in " + load.ScopeName(kind) + " scope")
	}
}

// writeSkillScope is skillScope for the routes that write.
func (r *request) writeSkillScope() (scope, error) {
	s, err := r.skillScope()
	if err == nil {
		err = s.writable()
	}
	return s, err
}

// skills is what the request's agent holds in s.
func (r *request) skills(s scope) ([]model.Skill, error) {
	held, err := r.held(s)
	return held.Skills, err
}

func skillViews(list []model.Skill) []skills.View {
	out := []skills.View{}
	for _, s := range list {
		out = append(out, skills.NewView(s, ""))
	}
	return out
}

func findSkill(list []model.Skill, name string) (model.Skill, error) {
	i := slices.IndexFunc(list, func(s model.Skill) bool { return s.Name == name })
	if i < 0 {
		return model.Skill{}, model.ResourceNotFound("skill", name)
	}
	return list[i], nil
}

// loadedSkill is the named skill of a route that writes one.
func (r *request) loadedSkill() (scope, []model.Skill, error) {
	s, err := r.writeSkillScope()
	if err != nil {
		return s, nil, err
	}
	list, err := r.skills(s)
	return s, list, err
}

func listSkills(r *request) (any, error) {
	s, err := r.skillScope()
	if err != nil {
		return nil, err
	}
	list, err := r.skills(s)
	if err != nil {
		return nil, err
	}
	return skillViews(list), nil
}

func getSkill(r *request) (any, error) {
	s, err := r.skillScope()
	if err != nil {
		return nil, err
	}
	list, err := r.skills(s)
	if err != nil {
		return nil, err
	}
	found, err := findSkill(list, r.params["name"])
	if err != nil {
		return nil, err
	}
	return skills.NewView(found, ""), nil
}

func createSkill(r *request) (any, error) {
	body, err := r.decode(createSkillType)
	if err != nil {
		return nil, err
	}
	s, err := r.writeSkillScope()
	if err != nil {
		return nil, err
	}
	if _, err := r.loaded(s); err != nil {
		return nil, err
	}
	wanted := model.Skill{Name: str(body, "name"), Enabled: true, Description: strPtr(body, "description"),
		Author: strPtr(body, "author"), Version: strPtr(body, "version"), Content: strPtr(body, "content"),
		Tools: strList(body, "tools")}
	m := r.skillEnv().Mutation(s.root)
	// Success must mean the text sent is the text kept.
	m.KeepText = true
	if _, err := m.Add(r.agent, wanted); err != nil {
		return nil, err
	}
	// The answer is the request, not what is on disk.
	return created{skills.NewView(wanted, "")}, nil
}

func importSkill(r *request) (any, error) {
	body, err := r.decode(importSkillType)
	if err != nil {
		return nil, err
	}
	s, err := r.writeSkillScope()
	if err != nil {
		return nil, err
	}
	added, err := r.skillEnv().Mutation(s.root).InstallLocal(str(body, "path"), []model.AgentType{r.agent}, strPtr(body, "name"))
	if err != nil {
		return nil, err
	}
	view := skills.NewView(added.Skill, "")
	view.AlreadyInstalled = added.AlreadyInstalled
	return view, nil
}

func updateSkill(r *request) (any, error) {
	body, err := r.decode(updateSkillType)
	if err != nil {
		return nil, err
	}
	s, list, err := r.loadedSkill()
	if err != nil {
		return nil, err
	}
	current, err := findSkill(list, r.params["name"])
	if err != nil {
		return nil, err
	}
	patch := skills.Patch{Name: strPtr(body, "name"), Description: strPtr(body, "description"),
		Author: strPtr(body, "author"), Version: strPtr(body, "version"), Content: strPtr(body, "content"),
		Enabled: boolPtr(body, "enabled")}
	if v, _ := body.Get("tools"); v != nil {
		tools := strList(body, "tools")
		patch.Tools = &tools
	}
	updated, err := r.skillEnv().Mutation(s.root).Update(r.agent, current, patch,
		func() []skills.PluginRoot { return manage.PluginRoots(r.server.log) })
	if err != nil {
		return nil, err
	}
	return skills.NewView(updated, ""), nil
}

func toggleSkill(enabled bool) handler {
	return func(r *request) (any, error) {
		_, list, err := r.loadedSkill()
		if err != nil {
			return nil, err
		}
		return nil, skills.SetEnabled(list, r.params["name"], enabled, r.agent,
			func() []skills.PluginRoot { return manage.PluginRoots(r.server.log) })
	}
}

func allSkills(r *request) (any, error) {
	s, err := r.scope()
	if err != nil {
		return nil, err
	}
	managed := r.flag("include_managed")
	roots := manage.PluginRoots(r.server.log)
	owned := func(s model.Skill) bool {
		path := s.CanonicalPath
		if path == nil {
			path = s.SourcePath
		}
		return path != nil && slices.ContainsFunc(roots, func(root skills.PluginRoot) bool {
			return paths.Within(skills.ExpandTilde(*path), root.Path)
		})
	}
	out := []skills.View{}
	for _, a := range r.everyAgent(s.forMCP()) {
		for _, s := range a.Skills {
			if managed || !owned(s) {
				out = append(out, skills.NewView(s, a.Agent))
			}
		}
	}
	return out, nil
}

func skillUsage(r *request) (any, error) {
	// A config that does not load lists nothing.
	held, err := load.Load(agents.Get(model.Claude), "", model.GlobalOnly, r.server.log)
	if err != nil {
		held.Skills = nil
	}
	type usage struct {
		Name     string `json:"name"`
		Count    uint64 `json:"usage_count"`
		LastUsed *int64 `json:"last_used_at,omitempty"`
	}
	out := []usage{}
	for _, u := range skills.ClaudeUsage(held.Skills) {
		out = append(out, usage(u))
	}
	return out, nil
}

func withheldSkills(r *request) (any, error) {
	s, err := r.scope()
	if err != nil || s.all {
		return []skills.View{}, err
	}
	at := model.WriteScope{ProjectRoot: s.root}
	list, err := skills.WithheldMasters(at, func() []skills.AgentSkills { return manage.AllSkills(at, r.server.log) })
	if err != nil {
		return nil, model.IOError(err)
	}
	return skillViews(list), nil
}

func skillsHealth(r *request) (any, error) {
	s, err := r.scope()
	if err != nil {
		return nil, err
	}
	var roster []model.AgentType
	if raw := r.optional("agents"); raw != nil {
		selected, err := model.ParseAgentSelection(*raw)
		if err != nil {
			return nil, invalidParam(err.Error())
		}
		if roster = selected.List; selected.All {
			roster = model.AllAgents
		}
	}
	scopes := []model.WriteScope{{ProjectRoot: s.root}}
	if s.all {
		scopes = []model.WriteScope{{}}
		if s.root != "" {
			scopes = append(scopes, model.WriteScope{ProjectRoot: s.root})
		}
	}
	out := []skills.Row{}
	for _, at := range scopes {
		rows, err := skills.Report(at, roster)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

func skillHolders(r *request) (any, error) {
	s, err := r.scope()
	if err == nil {
		err = s.writable()
	}
	if err != nil {
		return nil, err
	}
	remover := r.skillEnv().Remover(s.root)
	out := struct {
		Managed   []model.AgentType `json:"managed"`
		Unmanaged []model.AgentType `json:"unmanaged"`
		All       []model.AgentType `json:"all"`
	}{[]model.AgentType{}, []model.AgentType{}, []model.AgentType{}}
	for _, agent := range remover.HoldersOf(r.params["name"]) {
		out.All = append(out.All, agent)
		if remover.Managed(agent) {
			out.Managed = append(out.Managed, agent)
		} else {
			out.Unmanaged = append(out.Unmanaged, agent)
		}
	}
	return out, nil
}
