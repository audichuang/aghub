package query

// Every query of the app with its key, stale time and guard: requests/*.ts and
// the useQuery calls of the components. An empty root is this machine's global
// scope, as an absent one is in the TypeScript.

import (
	"context"
	"strconv"
	"time"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

const (
	listStale = 30 * time.Second
	bodyStale = 60 * time.Second
)

// Forward supplies the git token header of a remote connection, "" for none.
// It runs inside the fetch, so a token never reaches a key or the cache.
type Forward func(context.Context) (string, error)

func (f Forward) header(ctx context.Context) (string, error) {
	if f == nil {
		return "", nil
	}
	return f(ctx)
}

func simple[T any](key Key, stale time.Duration, fetch func(context.Context) (T, error)) Options[T] {
	return Options[T]{Key: key, StaleTime: stale, Fetch: fetch}
}

func AgentList(a *api.Client) Options[[]api.AgentInfo] {
	return simple(Key{"agents", "list"}, 0, a.ListAgents)
}

func AgentAvailability(a *api.Client) Options[[]api.AgentAvailabilityDto] {
	return simple(Key{"agents", "availability"}, 0, a.AgentAvailability)
}

func SkillCoverage(a *api.Client, scope, root string) Options[[]api.AgentSkillCoverageDto] {
	return simple(Key{"agents", "coverage", scope, root}, 0, func(ctx context.Context) ([]api.AgentSkillCoverageDto, error) {
		return a.SkillCoverage(ctx, scope, root)
	})
}

// DisabledAgents is loaded by logic.LoadDisabledAgents, which the caller binds.
func DisabledAgents(connectionID string, load func(context.Context) ([]string, error)) Options[[]string] {
	return simple(Key{"disabledAgents", connectionID}, 0, load)
}

func SkillList(a *api.Client, scope, root string) Options[[]api.SkillResponse] {
	return simple(Key{"skills", "list", scope, root}, listStale, func(ctx context.Context) ([]api.SkillResponse, error) {
		return a.ListSkills(ctx, scope, root, false)
	})
}

func SkillUsage(a *api.Client) Options[[]api.SkillUsageResponse] {
	return simple(Key{"skills", "usage"}, listStale, a.SkillUsage)
}

func GlobalSkillLock(a *api.Client) Options[api.GlobalSkillLockResponse] {
	return simple(Key{"skills", "lock", "global"}, listStale, a.GlobalSkillLock)
}

func ProjectSkillLock(a *api.Client, path string) Options[api.ProjectSkillLockResponse] {
	return simple(Key{"skills", "lock", "project", path}, listStale, func(ctx context.Context) (api.ProjectSkillLockResponse, error) {
		return a.ProjectSkillLock(ctx, path)
	})
}

// A body that is gone stays gone; anything else is worth one more try.
func bodyRetry(failures int, err error) bool { return !api.IsStatus(err, 404) && failures < 1 }

func SkillContent(a *api.Client, path, scope, root string) Options[string] {
	o := simple(Key{"skills", "content", path, scope, root}, bodyStale, func(ctx context.Context) (string, error) {
		return a.SkillContent(ctx, path, scope, root)
	})
	o.Retry, o.Disabled = bodyRetry, path == ""
	return o
}

func SkillTree(a *api.Client, path, scope, root string) Options[api.SkillTreeNodeResponse] {
	o := simple(Key{"skills", "tree", path, scope, root}, bodyStale, func(ctx context.Context) (api.SkillTreeNodeResponse, error) {
		return a.SkillTree(ctx, path, scope, root)
	})
	o.Retry, o.Disabled = bodyRetry, path == ""
	return o
}

// UpdateChecks is kept ten minutes: every check clones or asks each source.
func UpdateChecks(a *api.Client, scope, root string, offline bool, forward Forward) Options[[]api.SkillUpdateResponse] {
	return simple(Key{"skills", "check-updates", scope, root}, 10*time.Minute, func(ctx context.Context) ([]api.SkillUpdateResponse, error) {
		header, err := forward.header(ctx)
		if err != nil {
			return nil, err
		}
		return a.CheckSkillUpdates(ctx, scope, root, offline, header)
	})
}

// RepairPreview is the dry run behind the migration banner and dialog.
func RepairPreview(a *api.Client, scope, root string) Options[api.RepairResponse] {
	o := simple(Key{"skills", "repair-preview", scope, root}, 0, func(ctx context.Context) (api.RepairResponse, error) {
		return a.RepairSkills(ctx, api.RepairRequest{Scope: scope, ProjectRoot: root, DryRun: true})
	})
	o.Disabled = scope != "global" && root == ""
	return o
}

// WithheldSkills are the copies no agent reads.
func WithheldSkills(a *api.Client, scope, root string) Options[[]api.SkillResponse] {
	o := simple(Key{"skills", "withheld", scope, root}, 0, func(ctx context.Context) ([]api.SkillResponse, error) {
		return a.WithheldSkills(ctx, scope, root)
	})
	o.Disabled = scope != "global" && root == ""
	return o
}

func PruneLockPreview(a *api.Client, scope, root string) Options[api.PruneLockResponse] {
	return simple(Key{"skills", "prune-lock", scope, root}, 0, func(ctx context.Context) (api.PruneLockResponse, error) {
		no := false
		var project *string
		if root != "" {
			project = &root
		}
		return a.PruneSkillLock(ctx, api.PruneLockRequest{Scope: scope, ProjectRoot: project, Confirm: &no})
	})
}

func SkillSources(a *api.Client, scope, root string) Options[api.SourcesListResponse] {
	return simple(Key{"skills", "sources", "list", scope, root}, listStale, func(ctx context.Context) (api.SourcesListResponse, error) {
		return a.SkillSources(ctx, scope, root)
	})
}

func SourceDiff(a *api.Client, source, scope, root, ref string, forward Forward) Options[api.SourceDiffResponse] {
	o := simple(Key{"skills", "sources", "diff", source, scope, root, ref}, bodyStale, func(ctx context.Context) (api.SourceDiffResponse, error) {
		header, err := forward.header(ctx)
		if err != nil {
			return api.SourceDiffResponse{}, err
		}
		return a.DiffSkillSource(ctx, scope, root, source, ref, header)
	})
	o.Disabled = source == ""
	return o
}

// The dialogs' holder reads are dropped with the dialog and not retried.
func Holders[T any](key Key, load func(context.Context) (T, error)) Options[T] {
	o := simple(key, 0, load)
	o.GCTime, o.Retry = -1, never
	return o
}

func never(int, error) bool { return false }

func McpList(a *api.Client, scope, root string) Options[[]api.McpResponse] {
	return simple(Key{"mcps", "list", scope, root}, listStale, func(ctx context.Context) ([]api.McpResponse, error) {
		return a.ListMcps(ctx, scope, root)
	})
}

func SubAgentList(a *api.Client, scope, root string) Options[[]api.SubAgentResponse] {
	return simple(Key{"sub-agents", "list", scope, root}, listStale, func(ctx context.Context) ([]api.SubAgentResponse, error) {
		return a.ListAllSubAgents(ctx, scope, root)
	})
}

// GitCredentialStatus is an answer about the machine running aghub-api, hence
// the connection in the key and a family of its own.
func GitCredentialStatus(a *api.Client, connectionID, address string) Options[api.GitCredentialStatusResponse] {
	return simple(Key{"git-credential-status", connectionID, address}, bodyStale, func(ctx context.Context) (api.GitCredentialStatusResponse, error) {
		return a.GitCredentialStatus(ctx, address)
	})
}

func Credentials(a *api.Client) Options[[]api.CredentialResponse] {
	return simple(Key{"credentials", "list"}, 0, a.ListCredentials)
}

func SourceBindings(a *api.Client) Options[[]api.SourceCredentialBindingResponse] {
	return simple(Key{"credentials", "source-bindings"}, 0, a.ListSourceBindings)
}

func Providers(a *api.Client) Options[[]api.InferenceProviderResponse] {
	return simple(Key{"inference-providers", "list"}, listStale, a.ListProviders)
}

func ProviderPresets(a *api.Client) Options[[]api.InferenceProviderPresetResponse] {
	return simple(Key{"inference-providers", "presets"}, time.Hour, a.ListProviderPresets)
}

// AgentProviders is what opencode or codex has configured.
func AgentProviders(a *api.Client, agent string) Options[[]api.AgentProviderResponse] {
	return simple(Key{"inference-providers", "agent", agent}, listStale, func(ctx context.Context) ([]api.AgentProviderResponse, error) {
		return a.ListAgentProviders(ctx, agent)
	})
}

func CodexState(a *api.Client) Options[api.CodexProviderStateResponse] {
	return simple(Key{"inference-providers", "agent", "codex", "state"}, listStale, a.CodexState)
}

func ClaudeState(a *api.Client) Options[api.ClaudeProviderStateResponse] {
	return simple(Key{"inference-providers", "agent", "claude", "state"}, listStale, a.ClaudeState)
}

func CodeEditors(a *api.Client) Options[[]api.ToolInfoDto] {
	return simple(Key{"integrations", "code-editors"}, 0, a.ListCodeEditors)
}

const (
	marketPage = 100
	marketMax  = 1000
)

// MarketPage is the page of a search starting at offset, the pages before it
// already held. The endpoint only takes a limit, so each page asks for all.
func MarketPage(a *api.Client, term string, offset int) Options[[]api.MarketSkill] {
	return simple(Key{"market", "search", term, strconv.Itoa(offset)}, bodyStale, func(ctx context.Context) ([]api.MarketSkill, error) {
		limit := offset + min(marketPage, marketMax-offset)
		all, err := a.SearchMarket(ctx, term, limit)
		if err != nil {
			return nil, err
		}
		return all[min(offset, len(all)):min(limit, len(all))], nil
	})
}

// NextMarketOffset is where the page after last starts, false for no more.
// total counts what every page so far holds.
func NextMarketOffset(last []api.MarketSkill, total int) (int, bool) {
	return total, len(last) >= marketPage && total < marketMax
}

func Plugins(a *api.Client) Options[api.CCPluginListResponse] {
	return simple(Key{"plugins", "list"}, listStale, a.ListPlugins)
}

func PluginDetail(a *api.Client, pluginID string) Options[api.CCPluginDetailResponse] {
	key := pluginID
	if key == "" {
		key = "__no_plugin__"
	}
	o := simple(Key{"plugins", "detail", key}, listStale, func(ctx context.Context) (api.CCPluginDetailResponse, error) {
		return a.PluginDetail(ctx, pluginID)
	})
	o.Disabled = pluginID == ""
	return o
}

func PluginMarket(a *api.Client) Options[[]api.CCPluginMarketResponse] {
	return simple(Key{"plugins", "market"}, listStale, a.PluginMarket)
}

func Marketplaces(a *api.Client) Options[api.CCMarketplaceListResponse] {
	return simple(Key{"plugins", "marketplaces"}, listStale, a.ListMarketplaces)
}

func PluginCliStatus(a *api.Client) Options[api.CCPluginCliStatusResponse] {
	return simple(Key{"plugins", "cli-status"}, bodyStale, a.PluginCliStatus)
}
