// Package settings is the settings page (pages/settings/index.tsx), whose tab is
// ?tab= (appearance when absent; agents, integrations, logs, application).
package settings

import (
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// View makes the page.
func View(e *page.Env, r *ui.Route) { page.NotPorted(e, "settings") }
