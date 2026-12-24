package query

// What each write of requests/*.ts and of the components leaves stale, and what
// it asks for again. Call the one named after the write once the request
// returns. None of them waits for a refetch: a stuck or offline source must not
// hold up the write that triggered it.

import (
	"slices"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

var (
	skills       = Key{"skills"}
	skillLists   = Key{"skills", "list"}
	skillLocks   = Key{"skills", "lock"}
	repairs      = Key{"skills", "repair-preview"}
	withheld     = Key{"skills", "withheld"}
	contents     = Key{"skills", "content"}
	trees        = Key{"skills", "tree"}
	updateChecks = Key{"skills", "check-updates"}
	sources      = Key{"skills", "sources"}
	credentials  = Key{"credentials"}
	providers    = Key{"inference-providers"}
	plugins      = Key{"plugins"}
)

// SkillsWritten follows create, import, install, git-install, transfer,
// reconcile (whatever it answered), delete and a repair that was no dry run.
func (c *Client) SkillsWritten() {
	// The family includes the source diffs, which are too slow to ask for here.
	c.Invalidate(skills, false)
	for _, k := range []Key{skillLists, skillLocks, repairs, withheld} {
		c.Refetch(k)
	}
}

// SkillFilesRewritten follows apply-update, accept-rename and git sync.
func (c *Client) SkillFilesRewritten() {
	c.SkillBatchApplied()
	c.RefetchAfterWrite(updateChecks)
}

// SkillBatchApplied follows one batch of apply-updates; the update checks wait
// for AllUpdatesApplied. An open skill keeps its path, so only asking again
// shows the new text.
func (c *Client) SkillBatchApplied() {
	c.SkillsWritten()
	c.Refetch(contents)
	c.Refetch(trees)
}

// AllUpdatesApplied ends "update all", whether or not every batch got through.
func (c *Client) AllUpdatesApplied(failed bool) {
	if failed {
		c.SkillsWritten()
	}
	c.Invalidate(sources, true)
	c.RefetchAfterWrite(updateChecks)
}

// RepairFailed follows a repair that may have written part of its work.
func (c *Client) RepairFailed() {
	c.SkillsWritten()
	c.Invalidate(repairs, true)
}

// SkillsRefreshed is the skills page's refresh button, ahead of its own manual
// update check.
func (c *Client) SkillsRefreshed() {
	c.Refetch(skillLists)
	c.Invalidate(sources, true)
	c.Invalidate(repairs, true)
}

// SourcesChanged follows binding or unbinding a source.
func (c *Client) SourcesChanged() { c.Invalidate(sources, true) }

// EverySkillStale follows prune-lock, remove-all and a deep-linked install,
// which refetch the whole family. An install from a source also calls
// SourcesChanged.
func (c *Client) EverySkillStale() { c.Invalidate(skills, true) }

// AgentsToggled follows turning an agent on or off.
func (c *Client) AgentsToggled(connectionID string) {
	c.Invalidate(Key{"disabledAgents", connectionID}, true)
	c.Invalidate(repairs, true)
}

// McpsWritten follows every MCP write.
func (c *Client) McpsWritten() { c.Invalidate(Key{"mcps"}, true) }

// SubAgentsWritten follows every sub-agent write.
func (c *Client) SubAgentsWritten() { c.Invalidate(Key{"sub-agents"}, true) }

// CredentialsChanged follows creating, binding and deleting a credential: a
// source's answer, an auth failure included, depends on it.
func (c *Client) CredentialsChanged() {
	c.Invalidate(credentials, false)
	c.Invalidate(sources, false)
	c.Invalidate(updateChecks, false)
	c.Refetch(credentials)
	c.Refetch(sources)
	c.RefetchAfterWrite(updateChecks)
}

// ProvidersChanged follows creating and updating a provider, and any change to
// its models.
func (c *Client) ProvidersChanged() { c.Invalidate(providers, true) }

// ProviderDeleted takes the provider off the list without waiting for the
// refetch.
func (c *Client) ProviderDeleted(latinName string) {
	Edit(c, Key{"inference-providers", "list"}, func(list []api.InferenceProviderResponse) []api.InferenceProviderResponse {
		return slices.DeleteFunc(slices.Clone(list), func(p api.InferenceProviderResponse) bool { return p.LatinName == latinName })
	})
	c.ProvidersChanged()
}

// AgentProviderChanged follows a write to what agent ("opencode", "codex" or
// "claude") has configured, its state included.
func (c *Client) AgentProviderChanged(agent string) {
	c.Invalidate(Key{"inference-providers", "agent", agent}, true)
}

// ClaudeProviderUpdated also changes the provider list.
func (c *Client) ClaudeProviderUpdated() {
	c.AgentProviderChanged("claude")
	c.Invalidate(Key{"inference-providers", "list"}, true)
}

// PluginsWritten follows install and update.
func (c *Client) PluginsWritten() { c.Invalidate(plugins, true) }

// PluginsRemoved follows uninstall, and api.Client's UninstallPlugins and
// ReinstallPlugin whatever they answered, as either may fail half way: plugins carry skills, so those go stale too.
func (c *Client) PluginsRemoved() {
	c.PluginsWritten()
	c.Invalidate(skills, true)
}

// PluginToggled follows enable and disable; TogglePlugin calls it.
func (c *Client) PluginToggled() { c.Invalidate(skills, true) }

// MarketplacesChanged follows adding, updating and removing a marketplace.
func (c *Client) MarketplacesChanged() { c.PluginsRemoved() }
