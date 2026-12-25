package api

// Every endpoint src/lib/api.ts calls, in its order. A scope is "global",
// "project" or, for reads, "all"; "" means the default, "global". An empty
// project root is left out. Unlike api.ts, names in a path are always escaped:
// a "?" or "#" left bare would address another route.

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// query builds a query from key, value pairs, leaving empty values out.
func query(pairs ...string) url.Values {
	q := url.Values{}
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			q.Set(pairs[i], pairs[i+1])
		}
	}
	return q
}

func scoped(scope, root string) url.Values {
	if scope == "" {
		scope = "global"
	}
	return query("scope", scope, "project_root", root)
}

// writeScope is the scope of a create: the project root alone decides it.
func writeScope(root string) url.Values {
	if root == "" {
		return scoped("global", "")
	}
	return scoped("project", root)
}

// esc escapes one path segment.
var esc = EncodeURIComponent

func get[T any](ctx context.Context, c *Client, path string, q url.Values) (T, error) {
	return fetch[T](ctx, c, request{method: "GET", path: path, query: q})
}

func post[T any](ctx context.Context, c *Client, path string, body any, budget time.Duration) (T, error) {
	return fetch[T](ctx, c, request{method: "POST", path: path, body: body, timeout: budget})
}

func put[T any](ctx context.Context, c *Client, path string, body any) (T, error) {
	return fetch[T](ctx, c, request{method: "PUT", path: path, body: body})
}

// Agents.

func (c *Client) ListAgents(ctx context.Context) ([]AgentInfo, error) {
	return get[[]AgentInfo](ctx, c, "agents", nil)
}

func (c *Client) AgentAvailability(ctx context.Context) ([]AgentAvailabilityDto, error) {
	return get[[]AgentAvailabilityDto](ctx, c, "agents/availability", nil)
}

// DisabledAgents returns the agents aghub does not manage.
func (c *Client) DisabledAgents(ctx context.Context) (DisabledAgentsDto, error) {
	return get[DisabledAgentsDto](ctx, c, "agents/disabled", nil)
}

func (c *Client) SetDisabledAgents(ctx context.Context, agents []string) (DisabledAgentsDto, error) {
	return put[DisabledAgentsDto](ctx, c, "agents/disabled", SetDisabledAgentsRequest{Agents: agents})
}

func (c *Client) SkillCoverage(ctx context.Context, scope, root string) ([]AgentSkillCoverageDto, error) {
	return get[[]AgentSkillCoverageDto](ctx, c, "skills/coverage", scoped(scope, root))
}

// Skills.

func (c *Client) SkillHolders(ctx context.Context, name, scope, root string) (SkillHoldersResponse, error) {
	return get[SkillHoldersResponse](ctx, c, "skills/"+esc(name)+"/holders", scoped(scope, root))
}

func (c *Client) ListSkills(ctx context.Context, scope, root string, includeManaged bool) ([]SkillResponse, error) {
	q := scoped(scope, root)
	q.Set("include_managed", strconv.FormatBool(includeManaged))
	return get[[]SkillResponse](ctx, c, "agents/all/skills", q)
}

func (c *Client) CreateSkill(ctx context.Context, agent string, body CreateSkillRequest, root string) (SkillResponse, error) {
	return fetch[SkillResponse](ctx, c, request{method: "POST", path: "agents/" + esc(agent) + "/skills", query: writeScope(root), body: body})
}

func (c *Client) ImportSkill(ctx context.Context, agent string, body ImportSkillRequest, root string) (SkillResponse, error) {
	return fetch[SkillResponse](ctx, c, request{method: "POST", path: "agents/" + esc(agent) + "/skills/import", query: writeScope(root), body: body})
}

// RepairRequest asks to repair the skill layout; without DryRun it writes.
type RepairRequest struct {
	Scope       string `json:"scope"`
	ProjectRoot string `json:"project_root,omitzero"`
	Name        string `json:"name,omitzero"`
	DryRun      bool   `json:"dry_run"`
}

func (c *Client) RepairSkills(ctx context.Context, body RepairRequest) (RepairResponse, error) {
	return post[RepairResponse](ctx, c, "skills/repair", body, repairBudget)
}

// RepairSkillsNamed repairs names one request after the other and joins the
// reports; nil names is one bulk repair, as logic.RepairScope answers it.
func (c *Client) RepairSkillsNamed(ctx context.Context, body RepairRequest, names []string) (RepairResponse, error) {
	if names == nil {
		return c.RepairSkills(ctx, body)
	}
	all := RepairResponse{DryRun: body.DryRun, Scope: body.Scope, Skills: []RepairReportDto{}}
	for _, body.Name = range names {
		part, err := c.RepairSkills(ctx, body)
		if err != nil {
			return RepairResponse{}, err
		}
		all.Skills = append(all.Skills, part.Skills...)
		all.Refused = all.Refused || part.Refused
	}
	return all, nil
}

func (c *Client) InstallSkill(ctx context.Context, body InstallSkillRequest) (InstallSkillResponse, error) {
	return post[InstallSkillResponse](ctx, c, "skills/install", body, repairBudget)
}

// GetSkill is one agent's view of one skill; a missing skill is a 404.
func (c *Client) GetSkill(ctx context.Context, agent, name, scope, root string) (SkillResponse, error) {
	return get[SkillResponse](ctx, c, "agents/"+esc(agent)+"/skills/"+esc(name), scoped(scope, root))
}

// requestedAgents names every agent one action removes from, unless that is
// only the agent in the path.
func requestedAgents(q url.Values, agent string, agents []string) {
	named := []string{agent}
	for _, id := range agents {
		if id != agent && !slices.Contains(named, id) {
			named = append(named, id)
		}
	}
	if len(named) > 1 {
		q.Set("agents", strings.Join(named, ","))
	}
}

func (c *Client) DeleteSkill(ctx context.Context, agent, name, scope, root string, allAgents bool, agents []string) (DeleteSkillByPathResponse, error) {
	q := scoped(scope, root)
	q.Set("confirm", "true")
	if allAgents {
		q.Set("all_agents", "true")
	}
	requestedAgents(q, agent, agents)
	return fetch[DeleteSkillByPathResponse](ctx, c, request{method: "DELETE", path: "agents/" + esc(agent) + "/skills/" + esc(name), query: q, timeout: mutationBudget})
}

func (c *Client) OpenSkillFolder(ctx context.Context, path string) error {
	// Not OpenSkillFolderRequest: api.ts leaves its editor member out.
	return c.open(ctx, "skills/open", map[string]string{"skill_path": path})
}

// open posts to a route that answers 200 when it fails, with the reason as
// plain text (Rocket's Result<(), String>), so the status says nothing.
func (c *Client) open(ctx context.Context, path string, body any) error {
	payload, err := MarshalBody(body)
	if err != nil {
		return err
	}
	why, _, err := c.attempt(ctx, request{method: "POST", path: path}, c.Base+"/"+path, payload)
	if err == nil && len(why) > 0 {
		return errors.New(string(why))
	}
	return err
}

func (c *Client) EditSkillFolder(ctx context.Context, path string) error {
	return c.call(ctx, request{method: "POST", path: "skills/edit", body: EditSkillFolderRequest{SkillPath: path}}, nil)
}

func pathQuery(path, scope, root string) url.Values {
	q := scoped(scope, root)
	q.Set("path", path)
	return q
}

func (c *Client) SkillContent(ctx context.Context, path, scope, root string) (string, error) {
	return get[string](ctx, c, "skills/content", pathQuery(path, scope, root))
}

func (c *Client) SkillTree(ctx context.Context, path, scope, root string) (SkillTreeNodeResponse, error) {
	return get[SkillTreeNodeResponse](ctx, c, "skills/tree", pathQuery(path, scope, root))
}

func (c *Client) GlobalSkillLock(ctx context.Context) (GlobalSkillLockResponse, error) {
	return get[GlobalSkillLockResponse](ctx, c, "skills/lock/global", nil)
}

func (c *Client) SkillUsage(ctx context.Context) ([]SkillUsageResponse, error) {
	return get[[]SkillUsageResponse](ctx, c, "skills/usage", nil)
}

// WithheldSkills lists the stored skills no agent reads.
func (c *Client) WithheldSkills(ctx context.Context, scope, root string) ([]SkillResponse, error) {
	return get[[]SkillResponse](ctx, c, "skills/withheld", scoped(scope, root))
}

func (c *Client) ProjectSkillLock(ctx context.Context, path string) (ProjectSkillLockResponse, error) {
	return get[ProjectSkillLockResponse](ctx, c, "skills/lock/project", query("project_path", path))
}

func (c *Client) TransferSkill(ctx context.Context, body TransferRequest) (OperationBatchResponse, error) {
	return post[OperationBatchResponse](ctx, c, "skills/transfer", body, mutationBudget)
}

func (c *Client) ReconcileSkill(ctx context.Context, body ReconcileRequest) (OperationBatchResponse, error) {
	return post[OperationBatchResponse](ctx, c, "skills/reconcile", body, mutationBudget)
}

func (c *Client) DeleteSkillByPath(ctx context.Context, body DeleteSkillByPathRequest) (DeleteSkillByPathResponse, error) {
	return fetch[DeleteSkillByPathResponse](ctx, c, request{method: "DELETE", path: "skills/by-path", body: body, timeout: mutationBudget})
}

func (c *Client) DeleteSkillByName(ctx context.Context, body DeleteSkillByNameRequest) (DeleteSkillByNameResponse, error) {
	return fetch[DeleteSkillByNameResponse](ctx, c, request{method: "DELETE", path: "skills/by-name", body: body, timeout: mutationBudget})
}

func (c *Client) PruneSkillLock(ctx context.Context, body PruneLockRequest) (PruneLockResponse, error) {
	return post[PruneLockResponse](ctx, c, "skills/prune-lock", body, mutationBudget)
}

func (c *Client) GitCredentialStatus(ctx context.Context, address string) (GitCredentialStatusResponse, error) {
	return get[GitCredentialStatusResponse](ctx, c, "skills/git/credential-status", url.Values{"url": {address}})
}

// GitScan clones a repository into a server-side session; forward is the
// ForwardTokensHeader value or "".
func (c *Client) GitScan(ctx context.Context, body GitScanRequest, forward string) (GitScanResponse, error) {
	return fetch[GitScanResponse](ctx, c, request{method: "POST", path: "skills/git/scan", body: body, timeout: fetchBudget, forward: forward})
}

func (c *Client) GitInstall(ctx context.Context, body GitInstallRequest) (GitInstallResponse, error) {
	return post[GitInstallResponse](ctx, c, "skills/git/install", body, mutationBudget)
}

func (c *Client) GitSync(ctx context.Context, body GitSyncRequest) (GitSyncResponse, error) {
	return post[GitSyncResponse](ctx, c, "skills/git/sync", body, mutationBudget)
}

// updateList accepts the object of today's server and the bare array an older
// remote aghub-api of the same minor still sends.
type updateList []SkillUpdateResponse

func (u *updateList) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '[' {
		return json.Unmarshal(b, (*[]SkillUpdateResponse)(u))
	}
	var body CheckSkillUpdatesResponse
	err := json.Unmarshal(b, &body)
	*u = body.Results
	return err
}

func (c *Client) CheckSkillUpdates(ctx context.Context, scope, root string, offline bool, forward string) ([]SkillUpdateResponse, error) {
	q := scoped(scope, root)
	if offline {
		q.Set("offline", "true")
	}
	r := request{method: "GET", path: checkPath, query: q, timeout: fetchBudget, forward: forward}
	var out updateList
	reply := answer{out: &out}
	if err := c.call(ctx, r, &reply); err != nil {
		return nil, err
	}
	if offline {
		return out, nil
	}
	unreached, err := c.checkFromZIP(ctx, r, reply.header, out)
	if err != nil {
		return nil, err
	}
	c.setUnreached(scope, root, unreached)
	return out, nil
}

const (
	checkPath = "skills/check-updates"
	applyPath = "skills/apply-updates"
)

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	maps.Copy(out, v)
	return out
}

func (c *Client) ApplySkillUpdate(ctx context.Context, body ApplySkillUpdateRequest, forward string) (ApplySkillUpdateResponse, error) {
	return fetch[ApplySkillUpdateResponse](ctx, c, request{method: "POST", path: "skills/apply-update", body: body, timeout: fetchBudget, forward: forward})
}

func (c *Client) AcceptSkillRename(ctx context.Context, body AcceptRenameRequest, forward string) (AcceptRenameResponse, error) {
	return fetch[AcceptRenameResponse](ctx, c, request{method: "POST", path: "skills/accept-rename", body: body, timeout: fetchBudget, forward: forward})
}

func (c *Client) ApplySkillUpdates(ctx context.Context, body ApplySkillUpdatesRequest, forward string) (ApplySkillUpdatesResponse, error) {
	r := request{method: "POST", path: applyPath, body: body, timeout: BulkApplyTimeout(len(body.Names)), forward: forward}
	var out ApplySkillUpdatesResponse
	reply := answer{out: &out}
	if err := c.call(ctx, r, &reply); err != nil {
		return out, err
	}
	return out, c.applyFromZIP(ctx, r, reply.header, out.Results)
}

func (c *Client) SkillSources(ctx context.Context, scope, root string) (SourcesListResponse, error) {
	return get[SourcesListResponse](ctx, c, "skills/sources", scoped(scope, root))
}

func (c *Client) DiffSkillSource(ctx context.Context, scope, root, source, gitRef, forward string) (SourceDiffResponse, error) {
	q := scoped(scope, root)
	q.Set("source", source)
	if gitRef != "" {
		q.Set("git_ref", gitRef)
	}
	return fetch[SourceDiffResponse](ctx, c, request{method: "GET", path: "skills/sources/diff", query: q, timeout: fetchBudget, forward: forward})
}

// MCP servers.

func (c *Client) ListMcps(ctx context.Context, scope, root string) ([]McpResponse, error) {
	return get[[]McpResponse](ctx, c, "agents/all/mcps", scoped(scope, root))
}

func mcpPath(agent, name string) string { return "agents/" + esc(agent) + "/mcps/" + esc(name) }

func (c *Client) GetMcp(ctx context.Context, name, agent, scope string) (McpResponse, error) {
	return get[McpResponse](ctx, c, mcpPath(agent, name), scoped(scope, ""))
}

func (c *Client) CreateMcp(ctx context.Context, agent, scope string, body CreateMcpRequest, root string) (McpResponse, error) {
	return fetch[McpResponse](ctx, c, request{method: "POST", path: "agents/" + esc(agent) + "/mcps", query: scoped(scope, root), body: body})
}

// LinkedMcpRequest is CreateMcpRequest as a deep link fills it: the frontend
// posts the link's transport object as it came, a fraction of a second or an
// unknown member included, and lets the server judge it.
type LinkedMcpRequest struct {
	Name      string         `json:"name"`
	Transport map[string]any `json:"transport"`
	Timeout   *float64       `json:"timeout"`
}

func (c *Client) CreateLinkedMcp(ctx context.Context, agent, scope string, body LinkedMcpRequest, root string) (McpResponse, error) {
	return fetch[McpResponse](ctx, c, request{method: "POST", path: "agents/" + esc(agent) + "/mcps", query: scoped(scope, root), body: body})
}

// CreateMcpBatch installs one server for several agents, refused as a whole
// before any write when one cannot take it.
func (c *Client) CreateMcpBatch(ctx context.Context, scope string, body BatchCreateMcpRequest, root string) (AgentBatchResponse, error) {
	return fetch[AgentBatchResponse](ctx, c, request{method: "POST", path: "mcps/batch", query: scoped(scope, root), body: body})
}

func (c *Client) UpdateMcp(ctx context.Context, name, agent, scope string, body UpdateMcpRequest, root string) (McpResponse, error) {
	return fetch[McpResponse](ctx, c, request{method: "PUT", path: mcpPath(agent, name), query: scoped(scope, root), body: body})
}

func (c *Client) DeleteMcp(ctx context.Context, name, agent, scope, root string, agents []string) error {
	q := scoped(scope, root)
	q.Set("confirm", "true") // without it the server only previews
	requestedAgents(q, agent, agents)
	return c.call(ctx, request{method: "DELETE", path: mcpPath(agent, name), query: q}, nil)
}

func (c *Client) TransferMcp(ctx context.Context, body TransferRequest) (OperationBatchResponse, error) {
	return post[OperationBatchResponse](ctx, c, "mcps/transfer", body, 0)
}

func (c *Client) ReconcileMcp(ctx context.Context, body ReconcileRequest) (OperationBatchResponse, error) {
	return post[OperationBatchResponse](ctx, c, "mcps/reconcile", body, 0)
}

// Sub-agents.

func (c *Client) ListAllSubAgents(ctx context.Context, scope, root string) ([]SubAgentResponse, error) {
	return get[[]SubAgentResponse](ctx, c, "agents/all/sub-agents", scoped(scope, root))
}

func (c *Client) ListSubAgents(ctx context.Context, agent, scope, root string) ([]SubAgentResponse, error) {
	return get[[]SubAgentResponse](ctx, c, "agents/"+esc(agent)+"/sub-agents", scoped(scope, root))
}

func subAgentPath(agent, name string) string {
	return "agents/" + esc(agent) + "/sub-agents/" + esc(name)
}

func (c *Client) GetSubAgent(ctx context.Context, name, agent, scope, root string) (SubAgentResponse, error) {
	return get[SubAgentResponse](ctx, c, subAgentPath(agent, name), scoped(scope, root))
}

func (c *Client) CreateSubAgent(ctx context.Context, agent, scope string, body CreateSubAgentRequest, root string) (SubAgentResponse, error) {
	return fetch[SubAgentResponse](ctx, c, request{method: "POST", path: "agents/" + esc(agent) + "/sub-agents", query: scoped(scope, root), body: body})
}

func (c *Client) UpdateSubAgent(ctx context.Context, name, agent, scope string, body UpdateSubAgentRequest, root string) (SubAgentResponse, error) {
	return fetch[SubAgentResponse](ctx, c, request{method: "PUT", path: subAgentPath(agent, name), query: scoped(scope, root), body: body})
}

func (c *Client) DeleteSubAgent(ctx context.Context, name, agent, scope, root string) error {
	q := scoped(scope, root)
	q.Set("confirm", "true") // without it the server only previews
	return c.call(ctx, request{method: "DELETE", path: subAgentPath(agent, name), query: q}, nil)
}

func (c *Client) TransferSubAgent(ctx context.Context, body TransferRequest) (OperationBatchResponse, error) {
	return post[OperationBatchResponse](ctx, c, "sub-agents/transfer", body, 0)
}

func (c *Client) ReconcileSubAgent(ctx context.Context, body ReconcileRequest) (OperationBatchResponse, error) {
	return post[OperationBatchResponse](ctx, c, "sub-agents/reconcile", body, 0)
}

// Market and integrations.

// SearchMarket searches skills.sh; a limit of 0 is left to the server.
func (c *Client) SearchMarket(ctx context.Context, term string, limit int) ([]MarketSkill, error) {
	q := url.Values{"q": {term}}
	if limit != 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return get[[]MarketSkill](ctx, c, "skills-market/search", q)
}

func (c *Client) ListCodeEditors(ctx context.Context) ([]ToolInfoDto, error) {
	return get[[]ToolInfoDto](ctx, c, "integrations/code-editors", nil)
}

func (c *Client) OpenWithEditor(ctx context.Context, path string, editor CodeEditorType) error {
	return c.open(ctx, "integrations/open-with-editor", OpenWithEditorRequest{Path: path, Editor: editor})
}

// Credentials.

func (c *Client) ListCredentials(ctx context.Context) ([]CredentialResponse, error) {
	return get[[]CredentialResponse](ctx, c, "credentials", nil)
}

func (c *Client) ListSourceBindings(ctx context.Context) ([]SourceCredentialBindingResponse, error) {
	return get[[]SourceCredentialBindingResponse](ctx, c, "credentials/source-bindings", nil)
}

func (c *Client) CreateCredential(ctx context.Context, body CreateCredentialRequest) (CredentialResponse, error) {
	return post[CredentialResponse](ctx, c, "credentials", body, 0)
}

func (c *Client) BindSource(ctx context.Context, body SourceCredentialBindingRequest) (SourceCredentialBindingResponse, error) {
	return put[SourceCredentialBindingResponse](ctx, c, "credentials/source-bindings", body)
}

func (c *Client) remove(ctx context.Context, path string, q url.Values) error {
	return c.call(ctx, request{method: "DELETE", path: path, query: q}, nil)
}

func (c *Client) DeleteCredential(ctx context.Context, id string) error {
	return c.remove(ctx, "credentials/"+esc(id), nil)
}

// Inference providers.

func (c *Client) ListProviders(ctx context.Context) ([]InferenceProviderResponse, error) {
	return get[[]InferenceProviderResponse](ctx, c, "inference/providers", nil)
}

func (c *Client) ListProviderPresets(ctx context.Context) ([]InferenceProviderPresetResponse, error) {
	return get[[]InferenceProviderPresetResponse](ctx, c, "inference/presets", nil)
}

// providerPath is the path of an agent's providers; agent is "opencode",
// "codex" or "claude".
func providerPath(agent string, rest ...string) string {
	path := "inference/agents/" + agent + "/providers"
	for i, part := range rest {
		if i == 0 {
			part = esc(part)
		}
		path += "/" + part
	}
	return path
}

// ListAgentProviders lists opencode's or codex's providers.
func (c *Client) ListAgentProviders(ctx context.Context, agent string) ([]AgentProviderResponse, error) {
	return get[[]AgentProviderResponse](ctx, c, providerPath(agent), nil)
}

func (c *Client) CodexState(ctx context.Context) (CodexProviderStateResponse, error) {
	return get[CodexProviderStateResponse](ctx, c, "inference/agents/codex/state", nil)
}

func (c *Client) ClaudeState(ctx context.Context) (ClaudeProviderStateResponse, error) {
	return get[ClaudeProviderStateResponse](ctx, c, "inference/agents/claude/state", nil)
}

// ClearAgentState clears codex's or claude's provider state.
func (c *Client) ClearAgentState(ctx context.Context, agent string) error {
	return c.remove(ctx, "inference/agents/"+agent+"/state", nil)
}

func (c *Client) ProviderPassword(ctx context.Context, latinName string) (InferenceProviderPasswordResponse, error) {
	return get[InferenceProviderPasswordResponse](ctx, c, "inference/providers/"+esc(latinName)+"/password", nil)
}

func (c *Client) CreateProvider(ctx context.Context, body CreateInferenceProviderRequest) (InferenceProviderResponse, error) {
	return post[InferenceProviderResponse](ctx, c, "inference/providers", body, 0)
}

func (c *Client) UpdateProvider(ctx context.Context, latinName string, body UpdateInferenceProviderRequest) (InferenceProviderResponse, error) {
	return put[InferenceProviderResponse](ctx, c, "inference/providers/"+esc(latinName), body)
}

func (c *Client) DeleteProvider(ctx context.Context, latinName string) error {
	return c.remove(ctx, "inference/providers/"+esc(latinName), nil)
}

func (c *Client) CreateAgentProvider(ctx context.Context, agent string, body CreateAgentProviderRequest) (AgentProviderResponse, error) {
	return post[AgentProviderResponse](ctx, c, providerPath(agent), body, 0)
}

// UpdateAgentProvider updates opencode's or codex's provider; claude answers
// with its whole state, see UpdateClaudeProvider.
func (c *Client) UpdateAgentProvider(ctx context.Context, agent, id string, body UpdateAgentProviderRequest) (AgentProviderResponse, error) {
	return put[AgentProviderResponse](ctx, c, providerPath(agent, id), body)
}

func (c *Client) UpdateClaudeProvider(ctx context.Context, id string, body UpdateAgentProviderRequest) (ClaudeProviderStateResponse, error) {
	return put[ClaudeProviderStateResponse](ctx, c, providerPath("claude", id), body)
}

func (c *Client) SyncAgentProvider(ctx context.Context, agent, id string) (AgentProviderResponse, error) {
	return post[AgentProviderResponse](ctx, c, providerPath(agent, id, "sync"), nil, 0)
}

func (c *Client) DeleteAgentProvider(ctx context.Context, agent, id string) error {
	return c.remove(ctx, providerPath(agent, id), nil)
}

func (c *Client) UpdateCodexActiveProfile(ctx context.Context, body UpdateCodexActiveProfileRequest) (CodexProviderStateResponse, error) {
	return put[CodexProviderStateResponse](ctx, c, "inference/agents/codex/profile", body)
}

func (c *Client) UpdateCodexProfileProvider(ctx context.Context, profile string, body UpdateCodexProfileProviderRequest) (CodexProviderStateResponse, error) {
	return put[CodexProviderStateResponse](ctx, c, "inference/agents/codex/profiles/"+esc(profile)+"/provider", body)
}

// updateModels rewrites the model list of one provider, everything else
// unchanged.
func (c *Client) updateModels(ctx context.Context, latinName string, change func([]string) ([]string, error)) (InferenceProviderResponse, error) {
	var none InferenceProviderResponse
	providers, err := c.ListProviders(ctx)
	if err != nil {
		return none, err
	}
	i := slices.IndexFunc(providers, func(p InferenceProviderResponse) bool { return p.LatinName == latinName })
	if i < 0 {
		return none, fmt.Errorf("inference provider '%s' not found", latinName)
	}
	models, err := change(slices.Clone(providers[i].Models))
	if err != nil {
		return none, err
	}
	return c.UpdateProvider(ctx, providers[i].LatinName, UpdateInferenceProviderRequest{Models: &models})
}

func (c *Client) CreateModel(ctx context.Context, latinName, model string) (InferenceProviderResponse, error) {
	return c.updateModels(ctx, latinName, func(models []string) ([]string, error) {
		return append(models, model), nil
	})
}

func (c *Client) UpdateModel(ctx context.Context, latinName, model, next string) (InferenceProviderResponse, error) {
	return c.updateModels(ctx, latinName, func(models []string) ([]string, error) {
		i := slices.Index(models, model)
		if i < 0 {
			return nil, fmt.Errorf("inference model '%s' not found", model)
		}
		models[i] = next
		return models, nil
	})
}

func (c *Client) DeleteModel(ctx context.Context, latinName, model string) (InferenceProviderResponse, error) {
	return c.updateModels(ctx, latinName, func(models []string) ([]string, error) {
		if !slices.Contains(models, model) {
			return nil, fmt.Errorf("inference model '%s' not found", model)
		}
		return slices.DeleteFunc(models, func(m string) bool { return m == model }), nil
	})
}

// Claude Code plugins.

func pluginID(id string) url.Values { return url.Values{"plugin_id": {id}} }

func (c *Client) ListPlugins(ctx context.Context) (CCPluginListResponse, error) {
	return get[CCPluginListResponse](ctx, c, "plugins", nil)
}

func (c *Client) PluginDetail(ctx context.Context, id string) (CCPluginDetailResponse, error) {
	return get[CCPluginDetailResponse](ctx, c, "plugins/detail", pluginID(id))
}

func (c *Client) EnablePlugin(ctx context.Context, id string) (CCPluginResponse, error) {
	return fetch[CCPluginResponse](ctx, c, request{method: "POST", path: "plugins/enable", query: pluginID(id)})
}

func (c *Client) DisablePlugin(ctx context.Context, id string) (CCPluginResponse, error) {
	return fetch[CCPluginResponse](ctx, c, request{method: "POST", path: "plugins/disable", query: pluginID(id)})
}

func (c *Client) InstallPlugin(ctx context.Context, body CCPluginInstallRequest) (CCPluginInstallResponse, error) {
	return post[CCPluginInstallResponse](ctx, c, "plugins/install", body, 180*time.Second)
}

func (c *Client) UninstallPlugin(ctx context.Context, body CCPluginUninstallRequest) (CCPluginUninstallResponse, error) {
	return post[CCPluginUninstallResponse](ctx, c, "plugins/uninstall", body, 60*time.Second)
}

// ReinstallPlugin uninstalls and installs. A failure may leave it uninstalled.
func (c *Client) ReinstallPlugin(ctx context.Context, id, scope string, keepData bool) (CCPluginInstallResponse, error) {
	if _, err := c.UninstallPlugin(ctx, CCPluginUninstallRequest{PluginID: id, Scope: scope, KeepData: keepData}); err != nil {
		return CCPluginInstallResponse{}, err
	}
	return c.InstallPlugin(ctx, CCPluginInstallRequest{PluginID: id, Scope: scope})
}

// UninstallPlugins removes every plugin from each of its scopes, all at once.
// One failure stops none of the others; the error names each.
func (c *Client) UninstallPlugins(ctx context.Context, plugins []CCPluginResponse) error {
	var requests []CCPluginUninstallRequest
	for _, p := range plugins {
		for _, s := range p.Scopes {
			if r := (CCPluginUninstallRequest{PluginID: p.ID, Scope: s.Scope}); !slices.Contains(requests, r) {
				requests = append(requests, r)
			}
		}
	}
	errs := make([]error, len(requests))
	var wait sync.WaitGroup
	for i, r := range requests {
		wait.Go(func() { _, errs[i] = c.UninstallPlugin(ctx, r) })
	}
	wait.Wait()
	var failures []string
	for i, err := range errs {
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s (%s): %s", requests[i].PluginID, requests[i].Scope, err))
		}
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

func (c *Client) UpdatePlugin(ctx context.Context, body CCPluginUpdateRequest) (CCPluginUpdateResponse, error) {
	return post[CCPluginUpdateResponse](ctx, c, "plugins/update", body, 180*time.Second)
}

func (c *Client) OpenPluginFolder(ctx context.Context, id, scope string) error {
	q := pluginID(id)
	if scope != "" {
		q.Set("scope", scope)
	}
	return c.call(ctx, request{method: "POST", path: "plugins/open-folder", query: q}, nil)
}

func (c *Client) OpenPluginSkillInEditor(ctx context.Context, body CCPluginOpenSkillInEditorRequest) error {
	return c.call(ctx, request{method: "POST", path: "plugins/open-skill-in-editor", body: body}, nil)
}

func (c *Client) PluginConfig(ctx context.Context, id string) (CCPluginConfigResponse, error) {
	return get[CCPluginConfigResponse](ctx, c, "plugins/config", pluginID(id))
}

func (c *Client) UpdatePluginConfig(ctx context.Context, body CCPluginUpdateConfigRequest) (CCPluginConfigResponse, error) {
	return post[CCPluginConfigResponse](ctx, c, "plugins/config", body, 0)
}

func (c *Client) DeletePluginConfig(ctx context.Context, id string) (CCPluginConfigResponse, error) {
	return fetch[CCPluginConfigResponse](ctx, c, request{method: "DELETE", path: "plugins/config", query: pluginID(id)})
}

func (c *Client) PluginMarket(ctx context.Context) ([]CCPluginMarketResponse, error) {
	return fetch[[]CCPluginMarketResponse](ctx, c, request{method: "GET", path: "plugins-market", timeout: 30 * time.Second})
}

func (c *Client) ListMarketplaces(ctx context.Context) (CCMarketplaceListResponse, error) {
	return get[CCMarketplaceListResponse](ctx, c, "plugins/marketplaces", nil)
}

func (c *Client) AddMarketplace(ctx context.Context, body CCMarketplaceAddRequest) (CCMarketplaceMutationResponse, error) {
	return post[CCMarketplaceMutationResponse](ctx, c, "plugins/marketplaces", body, repairBudget)
}

func (c *Client) RemoveMarketplace(ctx context.Context, name string) (CCMarketplaceMutationResponse, error) {
	return fetch[CCMarketplaceMutationResponse](ctx, c, request{method: "DELETE", path: "plugins/marketplaces/" + esc(name)})
}

func (c *Client) UpdateMarketplace(ctx context.Context, name string) (CCMarketplaceMutationResponse, error) {
	return post[CCMarketplaceMutationResponse](ctx, c, "plugins/marketplaces/"+esc(name)+"/update", nil, repairBudget)
}

func (c *Client) PluginCliStatus(ctx context.Context) (CCPluginCliStatusResponse, error) {
	return get[CCPluginCliStatusResponse](ctx, c, "plugins/cli/status", nil)
}

func (c *Client) PrunePlugins(ctx context.Context, body CCPluginPruneRequest) (CCPluginPruneResponse, error) {
	return post[CCPluginPruneResponse](ctx, c, "plugins/prune", body, 120*time.Second)
}

func (c *Client) ValidatePlugin(ctx context.Context, body CCPluginValidateRequest) (CCPluginValidateResponse, error) {
	return post[CCPluginValidateResponse](ctx, c, "plugins/validate", body, 0)
}
