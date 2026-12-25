package api

import (
	"encoding/json"
	"slices"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skills"
)

func init() {
	handle("DELETE /skills/by-path", deleteSkillByPath)
	handle("DELETE /skills/by-name", deleteSkillByName)
	handle("POST /skills/prune-lock", pruneSkillLock)
	handle("POST /skills/repair", repairSkills)
	handle("POST /skills/transfer", transferSkill)
	handle("POST /skills/reconcile", reconcileSkill)
}

var (
	optAgents = &jsonc.Type{Kind: jsonc.List, Elem: jsonString}

	byPathType = object("DeleteSkillByPathRequest", field("source_path", jsonString), field("agents", optAgents),
		field("scope", jsonString), field("project_root", optString), field("all_agents", optBool), field("confirm", optBool))
	scopeTargetType = object("DeleteSkillScopeTarget", field("scope", jsonString), field("project_root", optString),
		field("agents", optAgents))
	byNameType = object("DeleteSkillByNameRequest", field("name", jsonString),
		field("scopes", &jsonc.Type{Kind: jsonc.List, Elem: scopeTargetType}), field("confirm", optBool))
	// Field names are camelCase here, as the Rust request spells them.
	pruneType  = object("PruneLockRequest", field("scope", jsonString), field("projectRoot", optString), field("confirm", optBool))
	repairType = object("RepairRequest", field("scope", jsonString), field("project_root", optString),
		field("name", optString), field("dry_run", optBool))
)

// skillRemoval is the body of a skill delete.
type skillRemoval struct {
	Success      bool     `json:"success"`
	DryRun       bool     `json:"dry_run"`
	Executed     bool     `json:"executed"`
	NeedsConfirm bool     `json:"needs_confirm"`
	Paths        []string `json:"paths"`
	Skipped      []string `json:"skipped"`
	DeletedPath  *string  `json:"deleted_path"`
	skills.PruneStatus
	Outcome string `json:"outcome"`
	Error   string `json:"error,omitempty"`
	*skills.HolderKeys
	Code string `json:"code,omitempty"`
}

// removedSkill folds the rows of one removal into the wire body.
func removedSkill(resp skills.RemovalResponse, name string, dryRun bool) (skillRemoval, error) {
	single, err := resp.Single(name, dryRun)
	if err != nil {
		return skillRemoval{}, err
	}
	view := single.RemovalView
	out := skillRemoval{Success: view.Success, DryRun: view.DryRun, Executed: view.Executed, NeedsConfirm: view.NeedsConfirm,
		Paths: view.Paths, Skipped: view.Skipped, DeletedPath: view.DeletedPath, PruneStatus: single.PruneStatus,
		Outcome: view.Outcome, HolderKeys: resp.Holders()}
	if _, refused := resp.Refusal(); refused && dryRun {
		out.Code = model.CodeUnsupportedOperation
	}
	return out, nil
}

func confirmed(body *jsonc.Object) bool {
	v := boolPtr(body, "confirm")
	return v != nil && *v
}

// writeTarget is the scope and the agents a delete body names.
func writeTarget(body *jsonc.Object) (string, []model.AgentType, error) {
	root, err := writeRoot(str(body, "scope"), strPtr(body, "project_root"))
	if err != nil {
		return "", nil, err
	}
	ids, err := agentNames(strList(body, "agents"))
	return root, ids, err
}

func deleteSkill(r *request) (any, error) {
	s, _, err := r.loadedSkill()
	if err != nil {
		return nil, err
	}
	// Every agent one user action removes from: a shared folder may go when all
	// of its readers are named.
	requested := []model.AgentType{r.agent}
	if list := r.optional("agents"); list != nil {
		more, err := agentList(*list)
		if err != nil {
			return nil, err
		}
		for _, id := range more {
			if !slices.Contains(requested, id) {
				requested = append(requested, id)
			}
		}
	}
	name, dryRun := r.params["name"], !r.flag("confirm")
	remover := r.skillEnv().Remover(s.root)
	resp, err := remover.Remove(skills.RemovalRequest{Name: name, Agents: requested, DryRun: dryRun,
		AllAgents: r.flag("all_agents"), Plugins: manage.PluginRoots(r.server.log)})
	if err != nil {
		return nil, err
	}
	return removedSkill(resp, name, dryRun)
}

func deleteSkillByPath(r *request) (any, error) {
	body, err := r.decode(byPathType)
	if err != nil {
		return nil, err
	}
	root, ids, err := writeTarget(body)
	if err != nil {
		return nil, err
	}
	dryRun := !confirmed(body)
	remover := r.skillEnv().Remover(root)
	resp, err := remover.RemoveAt(str(body, "source_path"),
		skills.RemovalRequest{Agents: ids, DryRun: dryRun, Plugins: manage.PluginRoots(r.server.log)})
	if err != nil {
		return nil, err
	}
	out, err := removedSkill(resp, "", dryRun)
	out.Error, _ = resp.Refusal()
	return out, err
}

func deleteSkillByName(r *request) (any, error) {
	body, err := r.decode(byNameType)
	if err != nil {
		return nil, err
	}
	list, _ := body.Get("scopes")
	scopes, _ := list.([]any)
	var targets []skills.ScopeRemoval
	for _, v := range scopes {
		root, ids, err := writeTarget(v.(*jsonc.Object))
		if err != nil {
			return nil, err
		}
		targets = append(targets, skills.ScopeRemoval{Remover: r.skillEnv().Remover(root), Agents: ids})
	}
	removed, err := skills.RemoveAcrossScopes(str(body, "name"), targets, !confirmed(body),
		func() []skills.PluginRoot { return manage.PluginRoots(r.server.log) })
	if err != nil {
		return nil, err
	}
	type row struct {
		Scope       string  `json:"scope"`
		ProjectRoot *string `json:"project_root"`
		Outcome     string  `json:"outcome"`
		Error       *string `json:"error"`
	}
	out := struct {
		Success   bool     `json:"success"`
		Outcome   string   `json:"outcome"`
		Scopes    []row    `json:"scopes"`
		Managed   []string `json:"still_read_by_managed"`
		Unmanaged []string `json:"still_read_by_unmanaged"`
	}{removed.Outcome != "partial", removed.Outcome, []row{},
		append([]string{}, removed.Holders.Managed...), append([]string{}, removed.Holders.Unmanaged...)}
	for _, done := range removed.Scopes {
		item := row{Scope: "global", Outcome: done.Outcome}
		if root := done.Scope.ProjectRoot; root != "" {
			item.Scope, item.ProjectRoot = "project", &root
		}
		if done.Err != nil {
			message := done.Err.Error()
			item.Outcome, item.Error = "failed", &message
		}
		out.Scopes = append(out.Scopes, item)
	}
	return out, nil
}

// pruneSkillLock reports every failure in the body, not as a status.
func pruneSkillLock(r *request) (any, error) {
	body, err := r.decode(pruneType)
	if err != nil {
		return nil, err
	}
	type reply struct {
		Pruned []string `json:"pruned"`
		DryRun bool     `json:"dryRun"`
		Error  *string  `json:"error,omitempty"`
	}
	failed := func(dryRun bool, message string) (any, error) {
		return reply{[]string{}, dryRun, &message}, nil
	}
	root, err := writeRoot(str(body, "scope"), strPtr(body, "projectRoot"))
	if err != nil {
		_, answer := errorReply(err)
		return failed(true, answer.Error)
	}
	dryRun := !confirmed(body)
	prune := skills.Prune
	if dryRun {
		prune = skills.PreviewPrune
	}
	pruned, err := prune(model.WriteScope{ProjectRoot: root})
	if err != nil {
		return failed(dryRun, err.Error())
	}
	return reply{Pruned: append([]string{}, pruned...), DryRun: dryRun}, nil
}

func repairSkills(r *request) (any, error) {
	body, err := r.decode(repairType)
	if err != nil {
		return nil, err
	}
	root, err := writeRoot(str(body, "scope"), strPtr(body, "project_root"))
	if err != nil {
		return nil, err
	}
	// A client that leaves the field out gets the preview.
	dryRun := true
	if v := boolPtr(body, "dry_run"); v != nil {
		dryRun = *v
	}
	m := r.skillEnv().Mutation(root)
	reports, err := m.Repair(strPtr(body, "name"), dryRun)
	if err != nil {
		return nil, err
	}
	type report struct {
		Name        string            `json:"name"`
		Shape       *string           `json:"shape"`
		Outcome     string            `json:"outcome"`
		Reason      *string           `json:"reason"`
		Fix         *string           `json:"fix"`
		Master      string            `json:"master"`
		Referrers   []string          `json:"referrers"`
		Unlinked    []string          `json:"unlinked"`
		Quarantined *string           `json:"quarantined"`
		Fused       []model.AgentType `json:"fused"`
	}
	out := struct {
		DryRun  bool     `json:"dry_run"`
		Scope   string   `json:"scope"`
		Skills  []report `json:"skills"`
		Refused bool     `json:"refused"`
	}{DryRun: dryRun, Scope: str(body, "scope"), Skills: []report{}}
	for _, done := range reports {
		item := report{Name: done.Name, Shape: shapeName(done.Shape), Outcome: done.Outcome.Kind, Master: done.Master,
			Referrers: done.Referrers, Unlinked: done.Unlinked, Quarantined: done.Quarantined, Fused: done.Fused}
		if done.Outcome.Kind == skills.Refused || done.Outcome.Kind == skills.Failed {
			item.Reason, item.Fix = &done.Outcome.Reason, &done.Outcome.Fix
			out.Refused = true
		}
		out.Skills = append(out.Skills, item)
	}
	return out, nil
}

// shapeName is a shape's one word: itself, or the key of the object it is.
func shapeName(shape any) *string {
	text, err := output.Marshal(shape)
	if err != nil {
		return nil
	}
	var name string
	if json.Unmarshal(text, &name) == nil && name != "" {
		return &name
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(text, &object) == nil {
		for key := range object {
			return &key
		}
	}
	return nil
}

func transferSkill(r *request) (any, error) {
	body, err := r.transferBody()
	if err != nil {
		return nil, err
	}
	return manage.TransferSkill(r.skillEnv(), body.source, body.destinations)
}

func reconcileSkill(r *request) (any, error) {
	body, err := r.reconcileBody()
	if err != nil {
		return nil, err
	}
	return manage.ReconcileSkill(r.skillEnv(), body.source, body.added, body.removed, body.confirm)
}
