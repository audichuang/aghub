package query

// requests/plugins.ts enable and disable: updatePluginCaches, so that the
// switch moves at once on the list, the detail and the market.

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// TogglePlugin enables or disables current, showing the new state before the
// server answers and putting all three caches back when it refuses.
func (c *Client) TogglePlugin(ctx context.Context, a *api.Client, current api.CCPluginResponse, enabled bool) (api.CCPluginResponse, error) {
	id := current.ID
	set := func(p api.CCPluginResponse) api.CCPluginResponse { p.Enabled = enabled; return p }
	restore := c.editPlugin(id, enabled, set, func(d api.CCPluginDetailResponse) api.CCPluginDetailResponse {
		d.Enabled = enabled
		return d
	})

	call := a.DisablePlugin
	if enabled {
		call = a.EnablePlugin
	}
	answer, err := call(ctx, id)
	if err != nil {
		restore()
		return answer, err
	}
	c.editPlugin(id, answer.Enabled,
		func(p api.CCPluginResponse) api.CCPluginResponse { return overlay(p, answer) },
		func(d api.CCPluginDetailResponse) api.CCPluginDetailResponse { return overlay(d, answer) })
	c.PluginToggled()
	return answer, nil
}

// editPlugin changes one plugin wherever it is cached.
func (c *Client) editPlugin(id string, enabled bool,
	entry func(api.CCPluginResponse) api.CCPluginResponse,
	detail func(api.CCPluginDetailResponse) api.CCPluginDetailResponse,
) (restore func()) {
	list := Edit(c, Key{"plugins", "list"}, func(old api.CCPluginListResponse) api.CCPluginListResponse {
		old.Plugins = slices.Clone(old.Plugins)
		for i, p := range old.Plugins {
			if p.ID == id {
				old.Plugins[i] = entry(p)
			}
		}
		return old
	})
	one := Edit(c, Key{"plugins", "detail", id}, detail)
	market := Edit(c, Key{"plugins", "market"}, func(old []api.CCPluginMarketResponse) []api.CCPluginMarketResponse {
		old = slices.Clone(old)
		for i := range old {
			if old[i].ID == id {
				old[i].Enabled = &enabled
			}
		}
		return old
	})
	return func() { list(); one(); market() }
}

// overlay is {...old, ...patch}: a member the answer leaves out keeps its value.
func overlay[T any](old T, patch api.CCPluginResponse) T {
	members := map[string]jsontext.Value{}
	for _, v := range []any{old, patch} {
		b, err := json.Marshal(v)
		var m map[string]jsontext.Value
		if err != nil || json.Unmarshal(b, &m) != nil {
			return old
		}
		maps.Copy(members, m)
	}
	b, err := json.Marshal(members)
	var out T
	if err != nil || json.Unmarshal(b, &out) != nil {
		return old
	}
	return out
}
