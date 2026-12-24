package logic

// testdata/vectors.golden is what the TypeScript of src/lib answers
// (gen/logic.mjs). Each entry below says which Go code answers the same call,
// reshaping arguments where the two differ.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

type pick = struct{ ID string }

func ids(list []pick) []string { return mapped(list, func(p pick) string { return p.ID }) }

func pluginIDs(list []api.CCPluginMarketResponse) []string {
	return mapped(list, func(p api.CCPluginMarketResponse) string { return p.ID })
}

func set(list []string) map[string]bool {
	out := map[string]bool{}
	for _, v := range list {
		out[v] = true
	}
	return out
}

func translate(key string, count *int) string {
	if count == nil {
		return key
	}
	b, _ := json.Marshal(*count)
	return key + ":" + string(b)
}

type groupItems struct {
	Name  string
	Items []struct{ Agent string }
}

type previewRow = api.RepairReportDto

func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// header is a forward header read back, since member order is no part of it.
func header(value string) any {
	b, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return err.Error()
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return err.Error()
	}
	return out
}

func deleteItems(items []struct {
	Agent, Source, Name *string
	SourcePath          *string `json:"source_path"`
}) []DeleteItem {
	value := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	out := []DeleteItem{}
	for _, i := range items {
		out = append(out, DeleteItem{value(i.Name), value(i.Agent), value(i.Source), value(i.SourcePath)})
	}
	return out
}

var answers = map[string]any{
	"agent-capabilities.supportsMcp":           SupportsMcp,
	"agent-capabilities.supportsMcpScope":      SupportsMcpScope,
	"agent-capabilities.supportsMcpTransport":  SupportsMcpTransport,
	"agent-capabilities.supportsSkill":         SupportsSkill,
	"agent-capabilities.supportsSkillScope":    SupportsSkillScope,
	"agent-capabilities.supportsSkillMutation": SupportsSkillMutation,
	"agent-capabilities.supportsSubAgent":      SupportsSubAgent,
	"agent-capabilities.supportsSubAgentScope": SupportsSubAgentScope,
	"agent-capabilities.needsMasterLink":       func(c api.AgentSkillCoverageDto) bool { return c.NeedsLink },
	"agent-capabilities.sharedWith": func(c api.AgentSkillCoverageDto) []string {
		return append([]string{}, c.SharedWith...)
	},
	"agent-capabilities.groupAgentsBySlot": func(installable []pick, c Coverage) any {
		return mapped(GroupAgentsBySlot(ids(installable), c), func(g SelectionGroup) any {
			return map[string]any{"shared": g.Shared, "members": mapped(g.Members, func(id string) any {
				return map[string]any{"id": id}
			})}
		})
	},
	"agent-capabilities.expandSelection":       ExpandSelection,
	"agent-capabilities.changeSharedSelection": ChangeSharedSelection,
	"app-update.downloadPercent":               DownloadPercent,
	"app-update.canStartUpdateWork":            CanStartUpdateWork,
	"apply-all-outcome.applyAllToast":          func(o ApplyAllOutcome) Toast { return ApplyAllToast(o, translate) },
	"batch-names.chunkNames":                   ChunkNames,
	"bulk-errors.bulkFailureItemsLabel": func(f []BulkFailedItem) any {
		count, items := BulkFailureItemsLabel(f)
		return map[string]any{"count": count, "items": items}
	},
	"connection-form.validateConnectionForm":              ValidateConnectionForm,
	"connection-form.isFormValid":                         IsConnectionFormValid,
	"connection-form.formToConnection":                    func(f ConnectionForm) any { return without(FormToConnection(f), "id") },
	"connection-form.connectionToForm":                    ConnectionToForm,
	"connection-logic.mergeConnections":                   MergeConnections,
	"connection-logic.baseUrlFromPort":                    BaseURLFromPort,
	"connection-logic.deriveSupportsCredentialForwarding": SupportsCredentialForwarding,
	"connection-logic.projectStatus":                      ProjectStatus,
	"connection-logic.selectConnectionView":               SelectConnectionView,
	"coverage-matrix.groupResourcesByName":                GroupResourcesByName,
	"coverage-matrix.buildCoverageRows":                   BuildCoverageRows,
	"coverage-matrix.planCellToggle":                      PlanCellToggle,
	"deep-link.parseDeepLink": func(raw string) any {
		intent, key := ParseDeepLink(raw)
		if intent == nil {
			return map[string]any{"ok": false, "error": key}
		}
		return map[string]any{"ok": true, "intent": intent}
	},
	"deep-link.formatTransportSummary":       TransportSummary,
	"sidebar-navigation.resolveSidebarItems": ResolveSidebarItems,
	"form-utils.getKeyPairErrorMessage":      func(e []KeyPairError) any { return orNil(KeyPairErrorMessage(e)) },
	"form-utils.validateKeyPairs":            ValidateKeyPairs,
	"form-utils.validateHttpUrl":             func(v string) any { return valid(ValidateHTTPURL(v)) },
	"form-utils.validatePositiveInteger": func(v string) any {
		return valid(ValidatePositiveInteger(v))
	},
	"git-token-forwarding.checkForwardSources": CheckForwardSources,
	"git-token-forwarding.encodeGitTokensHeader": func(m map[string]ForwardedToken) any {
		h, _ := EncodeGitTokens(m)
		return encoded{header(h)}
	},
	"git-token-forwarding.gitTokensHeader": func(m map[string]ForwardedToken) any {
		h, _ := GitTokensHeader(m)
		if h == "" {
			return nil
		}
		return map[string]any{api.ForwardTokensHeader: encoded{header(h)}}
	},
	"git-token-forwarding.shouldForwardGitTokens": func(in struct {
		ActiveConnectionID           string `json:"activeConnectionId"`
		SupportsCredentialForwarding bool
	}) bool {
		return ShouldForwardGitTokens(in.ActiveConnectionID, in.SupportsCredentialForwarding)
	},
	"group-agent-plan.computeGroupAgentStats": ComputeGroupAgentStats,
	"group-agent-plan.computeSkillAgentDiff":  ComputeSkillAgentDiff,
	"group-agent-plan.wouldOrphanSkill":       WouldOrphanSkill,
	"group-agent-plan.buildReconcilePlans":    BuildReconcilePlans,
	"mcp-utils.parseArgs":                     ParseArgs,
	"mcp-utils.formatArgs":                    FormatArgs,
	"mcp-utils.buildTransportFromForm":        TransportFromForm,
	"mcp-utils.capitalize":                    Capitalize,
	"utils.formatAgentName":                   Capitalize,
	"mcp-utils.getImportedMcpTransportType": func(c McpImportConfig) any {
		return orNil(ImportedTransportType(c))
	},
	"mcp-utils.toMcpImportServerConfig": ImportConfigFromTransport,
	"mcp-utils.serializeMcpImportJson": func(name string, t api.TransportDto) string {
		s, _ := McpImportJSON(name, t)
		return s
	},
	"utils.getMcpMergeKey":      McpMergeKey,
	"utils.getSubAgentMergeKey": SubAgentMergeKey,
	"utils.sortAgents": func(agents []string, all []pick) []string {
		return SortAgents(agents, ids(all))
	},
	"utils.sortAgentObjects": func(items []map[string]any, all []pick) any {
		return SortByAgent(items, ids(all), func(v map[string]any) *string {
			if s, ok := v["agent"].(string); ok {
				return &s
			}
			return nil
		})
	},
	"utils.filterItemsByAgentIds": func(items []map[string]any, only []string) any {
		return FilterByAgentIDs(items, only, func(v map[string]any) string { s, _ := v["agent"].(string); return s })
	},
	"remote-errors.asRemotePayload":           func(v json.RawMessage) *RemotePayload { return AsRemotePayload(v) },
	"remote-errors.remoteErrorMessage":        func(v json.RawMessage) string { return RemoteErrorMessage(v) },
	"remote-errors.sshConnectionErrorMessage": SSHConnectionErrorMessage,
	"remote-errors.remoteOutputSummary":       RemoteOutputSummary,
	"skill-agent-filter.filterGroupsByAgent": func(groups []map[string]any, agent string) any {
		return FilterByAgent(groups, agent, func(g map[string]any) (agents []string) {
			items, _ := g["items"].([]any)
			for _, item := range items {
				a, _ := item.(map[string]any)["agent"].(string)
				agents = append(agents, a)
			}
			return agents
		})
	},
	"skill-collision.findSkillCollisions":         FindSkillCollisions,
	"skill-context-cost.estimateSkillContextCost": EstimateSkillContextCost,
	"skill-context-cost.estimateTokens":           EstimateTokens,
	"skill-context-cost.listingBudgetChars":       ListingBudgetChars,
	"skill-context-cost.skillEntryChars": func(name, description string) int {
		return EstimateSkillContextCost([]CostInput{{name, description}}, 0).TotalChars
	},
	"skill-group-expansion.isGroupExpanded":      IsGroupExpanded,
	"skill-group-expansion.toggleGroupExpansion": ToggleGroupExpansion,
	"skill-group-status.sharedUncheckableReason": SharedUncheckableReason,
	"skill-group-status.uncheckableTooltipKey":   UncheckableTooltipKey,
	"skill-group-status.uncheckableDetails": func(rows []api.SkillUpdateResponse, limit *int) UncheckableList {
		if limit == nil {
			return UncheckableDetails(rows, 3)
		}
		return UncheckableDetails(rows, *limit)
	},
	"skill-migration.isBlocked":             IsBlocked,
	"skill-migration.migrationBannerModel":  MigrationBannerModel,
	"skill-migration.migrationRowFacts":     MigrationRowFacts,
	"skill-migration.migrationSummary":      MigrationSummary,
	"skill-migration.migrationToastMessage": MigrationToastMessage,
	"skill-migration.repairScope": func(preview, last []previewRow, picked []string) any {
		names, count := RepairScope(preview, last, picked)
		out := map[string]any{"count": count}
		if names != nil {
			out["names"] = names
		}
		return out
	},
	"skill-tags.allTags":   AllTags,
	"skill-tags.unionTags": UnionTags,
	"skill-tags.applyTagOp": func(tags SkillTags, names []string, op, raw string) SkillTags {
		next, _ := ApplyTagOp(tags, names, op, raw)
		return next
	},
	"skill-tags.matchesTagFilter":               MatchesTagFilter,
	"skill-update-batches.groupUpdatesBySource": GroupUpdatesBySource,
	"skill-update-batches.batchedSkillCount":    BatchedSkillCount,
	"skill-update-batches.judgedCommitsFor":     JudgedCommitsFor,
	"skills-page-url.parseScopeParam":           ParseScopeParam,
	"skills-page-url.serializeScopeParam":       SerializeScopeParam,
	"skills-page-url.selectSkillParams":         SelectSkill,
	"skills-page-url.selectSourceParams":        SelectSource,
	"skills-page-url.clearSelectionParams":      ClearSelection,
	"skills-page-url.resolveSourceRow": func(rows []map[string]any, value string) any {
		// The rows are any shape with these two members.
		typed := mapped(rows, func(m map[string]any) api.SourceSummaryResponse {
			source, _ := m["source"].(string)
			address, _ := m["sourceUrl"].(string)
			return api.SourceSummaryResponse{Source: source, SourceURL: address}
		})
		found := ResolveSourceRow(typed, value)
		if found == nil {
			return nil
		}
		return rows[slices.IndexFunc(typed, func(r api.SourceSummaryResponse) bool {
			return r.Source == found.Source && r.SourceURL == found.SourceURL
		})]
	},
	"source-coordinate.sourceCoordinate":      func(r LockSource) string { return SourceCoordinate(r.Source, r.SourceURL) },
	"source-skill-selection.toggleAgentGroup": ToggleAgentGroup,
	"source-skill-selection.toggleSkillPath":  ToggleSelection,
	"source-skill-selection.allSkillPaths":    AllSkillPaths,
	"source-skill-selection.selectedSkills": func(skills []api.SourceSkillDiff, selected []string) any {
		return mapped(SelectedSkills(skills, selected), func(s api.SourceSkillDiff) any {
			return map[string]any{"name": s.Name, "skillPath": s.SkillPath}
		})
	},
	"source-skill-url.sourceSkillUrl":          func(source, path, ref string) any { return orNil(SourceSkillURL(source, path, ref)) },
	"sidebar-navigation.normalizeSidebarItems": NormalizeSidebarItems,
	"sidebar-navigation.getDefaultSidebarHref": DefaultSidebarHref,
	"sidebar-navigation.isSidebarHrefActive":   IsSidebarHrefActive,
	"preference-write.preferenceWriteBasis": func(read bool, cached *[]string, fallback []string) any {
		if basis, ok := PreferenceWriteBasis(read, cached, fallback); ok {
			return basis
		}
		return nil
	},
	"use-plugin-install-state.usePluginInstallState": func(ops []struct {
		Do, ID string
		MS     int
	}) any {
		var p PluginInstalls
		now, out := time.UnixMilli(1_000_000), []any{}
		for _, op := range ops {
			switch op.Do {
			case "installing":
				p.MarkInstalling(api.CCPluginMarketResponse{ID: op.ID}, now)
			case "installed":
				if wait := p.MarkInstalled(op.ID, now); p.State(op.ID, now.Add(wait)) != "installed" {
					return "not installed when announced"
				}
			case "clear":
				p.Clear(op.ID)
			case "wait":
				now = now.Add(time.Duration(op.MS) * time.Millisecond)
				states, transient := map[string]string{}, []string{}
				for _, id := range []string{"a", "b"} {
					if s := p.State(id, now); s != "" {
						states[id] = s
					}
				}
				for _, plugin := range p.Transient() {
					transient = append(transient, plugin.ID)
				}
				out = append(out, map[string]any{"states": states, "transient": transient})
			}
		}
		return out
	},
	"plugin-version.formatPluginVersion":          FormatPluginVersion,
	"disabled-agents.disabledAgentsKey":           DisabledAgentsKey,
	"disabled-agents.resolveDisabledAgents":       ResolveDisabledAgents,
	"disabled-agents.resolveLegacyDisabledAgents": ResolveLegacyDisabledAgents,
	"delete-skill.splitDeleteTargets": func(items []DeleteItem, h Holders, unmanaged bool) any {
		return SplitDeleteTargets(items, h, unmanaged)
	},
	"delete-skill.scopeTargetsFor": ScopeTargetsFor,
	"delete-skill.buildBulkDeleteRequests": func(in struct {
		Groups           []DeleteGroup
		ResourceType     string
		BackendHolders   Holders
		IncludeUnmanaged bool
		ProjectPath      string
	}) BulkDeletePlan {
		return BuildBulkDeleteRequests(in.Groups, in.ResourceType, in.BackendHolders, in.IncludeUnmanaged, in.ProjectPath)
	},
	"delete-skill.collectUnmanagedDeleteTargets": CollectUnmanagedDeleteTargets,
	"delete-skill.interpretRemovalVerdict":       InterpretRemovalVerdict,
	"installed-set.installedKey":                 InstalledKey,
	"installed-set.buildInstalledSet": func(entries []InstalledSkillRef) []string {
		return slices.Sorted(maps.Keys(BuildInstalledSet(entries)))
	},
	"installed-set.isSkillInstalled": func(keys []string, source, name string) bool {
		set := map[string]bool{}
		for _, k := range keys {
			set[k] = true
		}
		return IsSkillInstalled(set, source, name)
	},
	"featured.isInstallShapedSource": IsInstallShapedSource,
	"featured.asMarketSkill":         AsMarketSkill,
	"featured.parseFeaturedCatalog": func(raw json.RawMessage) ([]FeaturedSkill, error) {
		return ParseFeaturedCatalog(raw)
	},
	"use-last-skill-check.backgroundUpdateNews": func(last *LastSkillCheck, checked *time.Time) any {
		var at time.Time
		if checked != nil {
			at = *checked
		}
		if n := BackgroundUpdateNews(last, at); n > 0 {
			return n
		}
		return nil
	},
	"skill-tags.normalizeTag":                         func(raw string) any { return orNil(NormalizeTag(raw)) },
	"key-pair-utils.keyPairToObject":                  KeyPairsToMap,
	"skill-detail-helpers.hasSupplementarySkillFiles": HasSupplementarySkillFiles,
	"skill-detail-helpers.countTreeNodes":             CountTreeNodes,
	"skill-detail-helpers.buildLocationGroups": func(items []api.SkillResponse, all []pick) []LocationGroup {
		return BuildLocationGroups(items, ids(all))
	},
	"group-plugins-by-marketplace.pluginMarketplaceKey": PluginMarketplaceKey,
	"group-plugins-by-marketplace.groupByMarketplace": func(plugins []pick) any {
		key := func(p pick) string { return PluginMarketplaceKey(p.ID) }
		groups := GroupByMarketplace(plugins, key, func(p pick) (string, bool) { return key(p), p.ID > "c" })
		return mapped(groups, func(g MarketplaceGroup[pick]) any {
			return map[string]any{"key": g.Key, "label": g.Label, "isGithub": g.IsGithub, "items": mapped(g.Items, func(p pick) any {
				return map[string]any{"id": p.ID}
			})}
		})
	},
	"plugin-market.filter": func(plugins []api.CCPluginMarketResponse, query, category string, transient []api.CCPluginMarketResponse) []string {
		return pluginIDs(FilterMarketPlugins(plugins, query, category, transient))
	},
	"plugin-market.categories": func(plugins []api.CCPluginMarketResponse) any {
		return mapped(PluginCategories(plugins), func(c string) any {
			key, fallback := PluginCategoryLabel(c)
			return map[string]any{"id": c, "key": key, "defaultValue": fallback}
		})
	},
	"plugin-market.installedCount": InstalledPluginsCount,
	"plugin-market.groups": func(plugins []api.CCPluginMarketResponse) any {
		return mapped(GroupMarketPlugins(plugins), func(g MarketplaceGroup[api.CCPluginMarketResponse]) any {
			return map[string]any{"key": g.Key, "label": g.Label, "isGithub": g.IsGithub, "items": pluginIDs(g.Items)}
		})
	},
	"plugin-market.expanded": func(plugins []api.CCPluginMarketResponse, query string, manual, installed []string) []string {
		return ExpandedMarketGroups(GroupMarketPlugins(plugins), query, manual, set(installed))
	},
	"plugin-market.installable": func(plugins []api.CCPluginMarketResponse, installed []string, marks map[string]string, selected []string) any {
		all := InstallablePlugins(plugins, set(installed), func(id string) string { return marks[id] })
		return map[string]any{"all": all, "selected": SelectedInstallable(selected, all)}
	},
	"plugin-market.sourceLink": MarketplaceSourceLink,
	"plugin-market.protected":  MarketplaceProtected,
	"search.skill":             SkillMatches,
	"search.mcp":               McpGroupMatches,
}

// valid is what the TypeScript validators answer: true or the key.
func valid(key string) any {
	if key == "" {
		return true
	}
	return key
}

// encoded marks a header the golden file holds in base64.
type encoded struct{ value any }

func (e encoded) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{"$header": e.value})
}

func without(v any, member string) any {
	b, _ := json.Marshal(v)
	var m map[string]any
	json.Unmarshal(b, &m)
	delete(m, member)
	return m
}

// normal drops what one side writes as null and the other leaves out.
func normal(v any, golden bool, fn string) any {
	switch x := v.(type) {
	case map[string]any:
		for k, entry := range x {
			if entry == nil {
				delete(x, k)
				continue
			}
			x[k] = normal(entry, golden, fn)
		}
	case []any:
		for i := range x {
			x[i] = normal(x[i], golden, fn)
		}
		// A Go set keeps no order.
		if fn == "installed-set.buildInstalledSet" {
			slices.SortFunc(x, func(a, b any) int { return strings.Compare(a.(string), b.(string)) })
		}
	case string:
		// A Go map keeps no order, so env and header lines come out sorted.
		if fn == "mcp-utils.serializeMcpImportJson" {
			lines := strings.Split(x, "\n")
			for i := range lines {
				lines[i] = strings.TrimSuffix(lines[i], ",")
			}
			slices.Sort(lines)
			return strings.Join(lines, "\n")
		}
		if golden && strings.HasPrefix(fn, "git-token-forwarding.") && !strings.HasPrefix(fn, "git-token-forwarding.check") {
			if b, err := base64.StdEncoding.DecodeString(x); err == nil && bytes.HasPrefix(b, []byte("{")) {
				return map[string]any{"$header": normal(header(x), false, fn)}
			}
		}
	}
	return v
}

func TestAnswersMatchTheTypeScript(t *testing.T) {
	raw, err := os.ReadFile("testdata/vectors.golden")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Fn     string
		Args   []json.RawMessage
		Out    any
		Throws *string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	failed := map[string]int{}
	for _, c := range cases {
		answer, ok := answers[c.Fn]
		if !ok {
			t.Errorf("nothing answers %s", c.Fn)
			continue
		}
		used[c.Fn] = true
		fn := reflect.ValueOf(answer)
		in := make([]reflect.Value, fn.Type().NumIn())
		for i := range in {
			v := reflect.New(fn.Type().In(i))
			if i < len(c.Args) && string(c.Args[i]) != "null" {
				if err := json.Unmarshal(c.Args[i], v.Interface()); err != nil {
					t.Fatalf("%s: argument %s: %v", c.Fn, c.Args[i], err)
				}
			}
			in[i] = v.Elem()
		}
		results := fn.Call(in)
		if last := results[len(results)-1]; last.Type() == reflect.TypeFor[error]() && !last.IsNil() {
			if c.Throws == nil {
				t.Errorf("%s%s: %v, want %v", c.Fn, c.Args, last.Interface(), c.Out)
			}
			continue
		}
		b, err := json.Marshal(results[0].Interface())
		if err != nil {
			t.Fatalf("%s: %v", c.Fn, err)
		}
		var got any
		json.Unmarshal(b, &got)
		got, want := normal(got, false, c.Fn), normal(c.Out, true, c.Fn)
		if c.Throws != nil || !reflect.DeepEqual(got, want) {
			if failed[c.Fn]++; failed[c.Fn] <= 2 {
				a, _ := json.Marshal(c.Args)
				w, _ := json.Marshal(want)
				g, _ := json.Marshal(got)
				t.Errorf("%s%.300s\n got %.300s\nwant %.300s", c.Fn, a, g, w)
			}
		}
	}
	for name, n := range failed {
		if n > 2 {
			t.Errorf("%s: %d cases differ", name, n)
		}
	}
	for name := range answers {
		if !used[name] {
			t.Errorf("no case for %s", name)
		}
	}
}
