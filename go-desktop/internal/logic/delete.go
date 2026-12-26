package logic

// requests/delete-skill.ts: what a delete dialog sends and how it reads the
// answer.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// DeleteItem is one row a dialog may delete; Source is "global" or "project".
type DeleteItem struct {
	Name       string `json:"name,omitzero"`
	Agent      string `json:"agent,omitzero"`
	Source     string `json:"source,omitzero"`
	SourcePath string `json:"source_path,omitzero"`
}

func (i DeleteItem) scope() string {
	if i.Source == "project" {
		return "project"
	}
	return "global"
}

// ScopeTarget is what one by-name delete removes in one scope.
type ScopeTarget struct {
	Scope       string   `json:"scope"`
	ProjectRoot *string  `json:"projectRoot,omitzero"`
	Agents      []string `json:"agents,omitzero"`
}

// Holders is the server's answer to who manages a skill.
type Holders struct {
	Managed []string            `json:"managed,omitzero"`
	ByGroup map[string]*Holders `json:"byGroup,omitzero"`
}

func (h Holders) group(key string) Holders {
	if g := h.ByGroup[key]; g != nil {
		return Holders{Managed: g.Managed}
	}
	return h
}

type DeleteTargets struct {
	Managed   []DeleteItem `json:"managed"`
	Unmanaged []DeleteItem `json:"unmanaged"`
	// Named is what the delete names: unmanaged rows only if the user opted in.
	Named []DeleteItem `json:"named"`
}

// SplitDeleteTargets splits by the server's classification, never a local guess.
func SplitDeleteTargets(items []DeleteItem, holders Holders, includeUnmanaged bool) DeleteTargets {
	managed := func(i DeleteItem) bool { return slices.Contains(holders.Managed, i.Agent) }
	with := filter(items, func(i DeleteItem) bool { return i.Agent != "" })
	t := DeleteTargets{Managed: filter(with, managed), Unmanaged: filter(with, func(i DeleteItem) bool { return !managed(i) })}
	t.Named = t.Managed
	if includeUnmanaged {
		t.Named = slices.Concat(t.Managed, t.Unmanaged)
	}
	return t
}

// ScopeTargetsFor is global first, then project: core stops at the first scope
// that does not finish.
func ScopeTargetsFor(items []DeleteItem, projectPath string) []ScopeTarget {
	out := []ScopeTarget{}
	for _, scope := range []string{"global", "project"} {
		agents := union(mapped(filter(items, func(i DeleteItem) bool { return i.Agent != "" && i.scope() == scope }),
			func(i DeleteItem) string { return i.Agent }))
		if len(agents) == 0 {
			continue
		}
		target := ScopeTarget{Scope: scope, Agents: agents}
		if scope == "project" && projectPath != "" {
			target.ProjectRoot = &projectPath
		}
		out = append(out, target)
	}
	return out
}

// DeleteGroup is one selected entry of a list; ResourceType is mcp, skill or ""
// for the request's own.
type DeleteGroup struct {
	Key          string       `json:"key"`
	Items        []DeleteItem `json:"items"`
	ResourceType string       `json:"resourceType,omitzero"`
}

// BulkDeleteRequest removes one MCP server from one agent.
type BulkDeleteRequest struct {
	Name        string   `json:"name"`
	Agent       string   `json:"agent"`
	Scope       string   `json:"scope"`
	ProjectRoot string   `json:"projectRoot,omitzero"`
	Agents      []string `json:"agents"`
}

// BulkSkillDelete removes one skill from every scope it is named in.
type BulkSkillDelete struct {
	Name   string        `json:"name"`
	Scopes []ScopeTarget `json:"scopes"`
	Agents []string      `json:"agents"`
}

type BulkDeletePlan struct {
	Requests         []BulkDeleteRequest `json:"requests"`
	SkillDeletes     []BulkSkillDelete   `json:"skillDeletes"`
	SkippedGroupKeys []string            `json:"skippedGroupKeys"`
}

func (g DeleteGroup) isSkill(resourceType string) bool {
	if g.ResourceType != "" {
		resourceType = g.ResourceType
	}
	return resourceType == "skill"
}

// BuildBulkDeleteRequests plans a bulk delete; resourceType is mcp, skill or
// mixed.
func BuildBulkDeleteRequests(groups []DeleteGroup, resourceType string, holders Holders, includeUnmanaged bool, projectPath string) BulkDeletePlan {
	plan := BulkDeletePlan{Requests: []BulkDeleteRequest{}, SkillDeletes: []BulkSkillDelete{}, SkippedGroupKeys: []string{}}
	seen := map[[3]string]bool{}
	for _, group := range groups {
		items := group.Items
		if group.isSkill(resourceType) {
			items = SplitDeleteTargets(items, holders.group(group.Key), includeUnmanaged).Named
		}
		valid := filter(items, func(i DeleteItem) bool { return i.Agent != "" })
		if len(valid) == 0 {
			plan.SkippedGroupKeys = append(plan.SkippedGroupKeys, group.Key)
			continue
		}
		if group.isSkill(resourceType) {
			scopes := ScopeTargetsFor(valid, projectPath)
			var agents []string
			for _, s := range scopes {
				agents = union(agents, s.Agents)
			}
			plan.SkillDeletes = append(plan.SkillDeletes, BulkSkillDelete{group.Key, scopes, agents})
			continue
		}
		for _, item := range valid {
			scope := item.scope()
			key := [3]string{item.Agent, item.Name, scope}
			if seen[key] {
				continue
			}
			seen[key] = true
			r := BulkDeleteRequest{Name: item.Name, Agent: item.Agent, Scope: scope,
				Agents: union(mapped(filter(valid, func(o DeleteItem) bool { return o.scope() == scope }), func(o DeleteItem) string { return o.Agent }))}
			if scope == "project" {
				r.ProjectRoot = projectPath
			}
			plan.Requests = append(plan.Requests, r)
		}
	}
	return plan
}

// CollectUnmanagedDeleteTargets is what the opt-in box would add.
func CollectUnmanagedDeleteTargets(groups []DeleteGroup, holders Holders, resourceType string) []DeleteItem {
	out := []DeleteItem{}
	for _, g := range groups {
		if g.isSkill(resourceType) {
			out = append(out, SplitDeleteTargets(g.Items, holders.group(g.Key), false).Unmanaged...)
		}
	}
	return out
}

// HoldersReader asks skills/{name}/holders for one scope.
type HoldersReader func(ctx context.Context, name, scope, root string) (api.SkillHoldersResponse, error)

// FetchHoldersForSkill merges the managed holders of the scopes items are in.
func FetchHoldersForSkill(ctx context.Context, read HoldersReader, name string, items []DeleteItem, projectPath string) (Holders, error) {
	scopes := union(mapped(items, DeleteItem.scope))
	if len(scopes) == 0 {
		scopes = []string{"global"}
	}
	managed := []string{}
	for _, scope := range scopes {
		root := ""
		if scope == "project" {
			root = projectPath
		}
		res, err := read(ctx, name, scope, root)
		if err != nil {
			return Holders{}, err
		}
		managed = union(managed, res.Managed)
	}
	return Holders{Managed: managed}, nil
}

// FetchBulkHolders does that for every skill group.
func FetchBulkHolders(ctx context.Context, read HoldersReader, groups []DeleteGroup, resourceType, projectPath string) (Holders, error) {
	out := Holders{Managed: []string{}, ByGroup: map[string]*Holders{}}
	for _, g := range groups {
		if !g.isSkill(resourceType) {
			continue
		}
		name := g.Key
		if len(g.Items) > 0 {
			name = g.Items[0].Name
		}
		h, err := FetchHoldersForSkill(ctx, read, name, g.Items, projectPath)
		if err != nil {
			return Holders{}, err
		}
		if prior := out.ByGroup[g.Key]; prior != nil {
			h.Managed = union(prior.Managed, h.Managed)
		}
		out.ByGroup[g.Key] = &h
		out.Managed = union(out.Managed, h.Managed)
	}
	return out, nil
}

// A delete's verdict is removed, absent, kept, partial, lock-only or refused.

// InterpretRemovalVerdict reads the outcome; an intent of "clean-lock" turns
// absent into lock-only.
func InterpretRemovalVerdict(outcome api.RemovalOutcomeKind, intent string) string {
	switch outcome {
	case "absent":
		if intent == "clean-lock" {
			return "lock-only"
		}
		return "absent"
	case "removed", "kept", "partial":
		return string(outcome)
	}
	return "refused"
}

// DeleteIntent is from-agents, all-agents, clean-lock or by-path.
type DeleteIntent struct {
	Kind             string
	Agents           []string
	IncludeUnmanaged bool
	// by-path only
	SourcePath, Scope string
	ProjectRoot       *string
}

// Text is i18next's t with its interpolation values.
type Text func(key string, values map[string]string) string

// Refusal is how a failed delete is to be shown.
type Refusal struct {
	IsRefusal          bool                 `json:"isRefusal"`
	RetryWithUnmanaged bool                 `json:"retryWithUnmanaged"`
	Code               string               `json:"code,omitzero"`
	RejectedTargets    []api.RejectedTarget `json:"rejectedTargets,omitzero"`
	Message            string               `json:"message,omitzero"`
}

// InterpretRefusal tells the server's whole-batch preflight refusal, by its code
// and targets, from every other failure.
func InterpretRefusal(err error, includeUnmanaged bool, name string, t Text) Refusal {
	body := api.ErrorBodyOf(err)
	if body == nil || body.Code != "UNSUPPORTED_OPERATION" || len(body.RejectedTargets) == 0 {
		return Refusal{Message: err.Error()}
	}
	targets := body.RejectedTargets
	r := Refusal{IsRefusal: true, Code: body.Code, RejectedTargets: targets}
	if i := slices.IndexFunc(targets, func(x api.RejectedTarget) bool { return x.Kind == "git" }); i >= 0 {
		r.Message = t("deleteSkillKeptGit", map[string]string{"name": name, "path": targets[i].Path})
		return r
	}
	onlyUnmanaged := !slices.ContainsFunc(targets, func(x api.RejectedTarget) bool {
		return x.Kind != "shared" || len(x.Readers) == 0 ||
			slices.ContainsFunc(x.Readers, func(r api.RejectedTargetReader) bool { return r.Managed })
	})
	if r.RetryWithUnmanaged = !includeUnmanaged && onlyUnmanaged; r.RetryWithUnmanaged {
		r.Message = t("deleteSkillRetryWithUnmanaged", nil)
		return r
	}
	r.Message = strings.Join(mapped(targets, func(x api.RejectedTarget) string { return x.Reason }), "; ")
	return r
}

// FormatDeleteMessage words a verdict, "" for removed and absent. context is
// "single" or "bulk".
func FormatDeleteMessage(verdict, name string, t Text, context string, err error) string {
	if context == "bulk" {
		switch verdict {
		case "kept":
			return t("bulkDeleteKept", nil)
		case "partial":
			return t("bulkDeletePartial", nil)
		}
	}
	values := map[string]string{"name": name}
	switch verdict {
	case "kept":
		return t("deleteSkillKeptSharedMaster", values)
	case "partial":
		return t("deleteSkillPartial", values)
	case "lock-only":
		return t("sourceRemovedCleanLockOnly", values)
	case "refused":
		if err != nil {
			return err.Error()
		}
		return t("failedToDeleteSkill", nil)
	}
	return ""
}

// DeleteClient is the part of api.Client a delete uses.
type DeleteClient interface {
	GetSkill(ctx context.Context, agent, name, scope, root string) (api.SkillResponse, error)
	DeleteSkill(ctx context.Context, agent, name, scope, root string, allAgents bool, agents []string) (api.DeleteSkillByPathResponse, error)
	DeleteSkillByPath(ctx context.Context, body api.DeleteSkillByPathRequest) (api.DeleteSkillByPathResponse, error)
	DeleteSkillByName(ctx context.Context, body api.DeleteSkillByNameRequest) (api.DeleteSkillByNameResponse, error)
}

// DeleteResult is the end of one delete.
type DeleteResult struct {
	Verdict              string
	Success              bool
	Message              string
	Err                  error
	UnmanagedKept        bool
	StillReadByUnmanaged []string
	RetryWithUnmanaged   bool
}

// DeleteSkillOptions says what to delete. Scopes, when set, deletes by name in
// every scope; else Agent, Scope and ProjectRoot do, unless the intent is
// by-path.
type DeleteSkillOptions struct {
	Name, Agent, Scope, ProjectRoot string
	Scopes                          []ScopeTarget
	Intent                          DeleteIntent
	Context                         string
	Text                            Text
	// Invalidate is called once the server may have changed, whatever it said.
	Invalidate func()
}

// goneAfterTimeout proves that no targeted agent still reads the skill. A
// timeout proves nothing by itself, and any doubt is a no.
func goneAfterTimeout(ctx context.Context, err error, client DeleteClient, name string, targets []ScopeTarget) bool {
	var timedOut *api.TimeoutError
	if !errors.As(err, &timedOut) {
		return false
	}
	for _, target := range targets {
		root := ""
		if target.Scope == "project" && target.ProjectRoot != nil {
			root = *target.ProjectRoot
		}
		if len(target.Agents) == 0 {
			return false
		}
		for _, agent := range target.Agents {
			if _, err := client.GetSkill(ctx, agent, name, target.Scope, root); !api.IsStatus(err, 404) {
				return false
			}
		}
	}
	return true
}

// DeleteSkill runs one delete and reads its verdict.
func DeleteSkill(ctx context.Context, client DeleteClient, o DeleteSkillOptions) (DeleteResult, error) {
	t, intent := o.Text, o.Intent
	invalidate := func() {
		if o.Invalidate != nil {
			o.Invalidate()
		}
	}
	failed := func(err error, targets []ScopeTarget) DeleteResult {
		invalidate()
		if intent.Kind != "clean-lock" && goneAfterTimeout(ctx, err, client, o.Name, targets) {
			return DeleteResult{Verdict: "removed", Success: true}
		}
		r := InterpretRefusal(err, intent.IncludeUnmanaged, o.Name, t)
		return DeleteResult{Verdict: "refused", Message: r.Message, Err: err, RetryWithUnmanaged: r.RetryWithUnmanaged}
	}
	done := func(res api.DeleteSkillByPathResponse) DeleteResult {
		invalidate()
		out := DeleteResult{
			Verdict:              InterpretRemovalVerdict(res.Outcome, intent.Kind),
			UnmanagedKept:        len(res.StillReadByUnmanaged) > 0,
			StillReadByUnmanaged: res.StillReadByUnmanaged,
		}
		out.Success = out.Verdict == "removed" || out.Verdict == "absent"
		if !out.Success && out.Verdict != "refused" {
			out.Message = FormatDeleteMessage(out.Verdict, o.Name, t, o.Context, nil)
		}
		return out
	}

	switch {
	case intent.Kind == "by-path":
		if intent.SourcePath == "" {
			return DeleteResult{}, errors.New("sourcePath is required for by-path deletion")
		}
		scope, root := intent.Scope, intent.ProjectRoot
		if scope == "" {
			scope = "global"
		}
		if scope != "project" {
			root = nil
		}
		yes := true
		res, err := client.DeleteSkillByPath(ctx, api.DeleteSkillByPathRequest{
			SourcePath: intent.SourcePath, Confirm: &yes, Agents: intent.Agents, Scope: scope, ProjectRoot: root,
		})
		if err != nil {
			return failed(err, []ScopeTarget{{Scope: scope, ProjectRoot: root, Agents: intent.Agents}}), nil
		}
		return done(res), nil

	case len(o.Scopes) > 0:
		yes := true
		res, err := client.DeleteSkillByName(ctx, api.DeleteSkillByNameRequest{
			Name: o.Name, Confirm: &yes,
			Scopes: mapped(o.Scopes, func(s ScopeTarget) api.DeleteSkillScopeTarget {
				root := s.ProjectRoot
				if s.Scope != "project" {
					root = nil
				}
				return api.DeleteSkillScopeTarget{Scope: s.Scope, ProjectRoot: root, Agents: s.Agents}
			}),
		})
		if err != nil {
			out := failed(err, o.Scopes)
			out.Err = nil
			return out, nil
		}
		invalidate()
		return readByName(res, o), nil
	}

	if o.Agent == "" {
		return DeleteResult{}, errors.New("agent is required for by-name skill deletion")
	}
	scope, root := o.Scope, o.ProjectRoot
	if scope == "" {
		scope = "global"
	}
	if scope != "project" {
		root = ""
	}
	var agents []string
	if intent.Kind == "from-agents" {
		agents = intent.Agents
	}
	res, err := client.DeleteSkill(ctx, o.Agent, o.Name, scope, root, intent.Kind == "all-agents" || intent.Kind == "clean-lock", agents)
	if err != nil {
		target := ScopeTarget{Scope: scope, Agents: agents}
		if root != "" {
			target.ProjectRoot = &root
		}
		return failed(err, []ScopeTarget{target}), nil
	}
	return done(res), nil
}

func readByName(res api.DeleteSkillByNameResponse, o DeleteSkillOptions) DeleteResult {
	t := o.Text
	out := DeleteResult{UnmanagedKept: len(res.StillReadByUnmanaged) > 0, StillReadByUnmanaged: res.StillReadByUnmanaged}
	if res.Outcome == "removed" || res.Outcome == "absent" {
		out.Verdict, out.Success = string(res.Outcome), true
		return out
	}
	label := func(scope string) string {
		if scope == "project" {
			return t("scopeProject", nil)
		}
		return t("scopeGlobal", nil)
	}
	// The last row is the scope the core stopped at; those before it were run.
	last := api.DeleteSkillScopeResult{Scope: "global"}
	var written []api.DeleteSkillScopeResult
	if n := len(res.Scopes); n > 0 {
		last, written = res.Scopes[n-1], res.Scopes[:n-1]
	}
	var reason string
	switch {
	case last.Error != nil:
		reason = *last.Error
	case last.Outcome == "kept" || last.Outcome == "partial":
		reason = FormatDeleteMessage(string(last.Outcome), o.Name, t, o.Context, nil)
	default:
		reason = t("failedToDeleteSkill", nil)
	}
	out.Verdict, out.Message = "refused", reason
	if res.Outcome == "partial" {
		out.Verdict = "partial"
	}
	if len(written) > 0 {
		out.Message = t("deleteSkillCrossScopePartial", map[string]string{
			"writtenScope": strings.Join(mapped(written, func(s api.DeleteSkillScopeResult) string { return label(s.Scope) }), ", "),
			"failedScope":  label(last.Scope),
			"reason":       reason,
		})
	}
	return out
}
