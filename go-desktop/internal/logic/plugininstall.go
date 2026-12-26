package logic

// hooks/use-plugin-install-state.ts.

import (
	"maps"
	"slices"
	"time"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// minInstalling keeps a fast install visible.
const minInstalling = 800 * time.Millisecond

// PluginInstalls is what the plugin market shows of the installs started in it.
// The zero value is empty. States follow from the time asked for, so that there
// is no timer to cancel; the caller redraws when MarkInstalled says.
type PluginInstalls struct{ rows map[string]pluginInstall }

type pluginInstall struct {
	plugin *api.CCPluginMarketResponse
	// started is zero for an install this market did not start, done until it
	// ended.
	started, done time.Time
}

func (r pluginInstall) installed(now time.Time) bool { return !r.done.IsZero() && !now.Before(r.done) }

func (p *PluginInstalls) set(id string, r pluginInstall) {
	if p.rows == nil {
		p.rows = map[string]pluginInstall{}
	}
	p.rows[id] = r
}

// State is "installing", "installed" or "".
func (p *PluginInstalls) State(id string, now time.Time) string {
	r := p.rows[id]
	switch {
	case r.installed(now):
		return "installed"
	case !r.started.IsZero():
		return "installing"
	}
	return ""
}

// Transient are the plugins to keep listed though the market may stop reporting
// them, ordered by id.
func (p *PluginInstalls) Transient() []api.CCPluginMarketResponse {
	out := []api.CCPluginMarketResponse{}
	for _, id := range slices.Sorted(maps.Keys(p.rows)) {
		if plugin := p.rows[id].plugin; plugin != nil {
			out = append(out, *plugin)
		}
	}
	return out
}

// MarkInstalling starts over when the plugin was marked before.
func (p *PluginInstalls) MarkInstalling(plugin api.CCPluginMarketResponse, now time.Time) {
	p.set(plugin.ID, pluginInstall{plugin: &plugin, started: now})
}

// MarkInstalled returns how long until State says so.
func (p *PluginInstalls) MarkInstalled(id string, now time.Time) time.Duration {
	r := p.rows[id]
	if r.installed(now) {
		return 0
	}
	started := r.started
	if started.IsZero() {
		started = now
	}
	wait := max(0, minInstalling-now.Sub(started))
	r.done = now.Add(wait)
	p.set(id, r)
	return wait
}

// Clear forgets the plugin, as after a failed install.
func (p *PluginInstalls) Clear(id string) { delete(p.rows, id) }
