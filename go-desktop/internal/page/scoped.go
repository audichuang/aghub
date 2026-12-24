package page

import (
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// Scoped is a copy of e for panels that another page shows: they send through
// client, and where they navigate stays theirs.
//
// Take it once the agents have loaded: it does not follow what e opens later.
func (e *Env) Scoped(client *api.Client) *Env {
	c := *e
	c.API, c.Router, c.open = client, ui.NewRouter("/"), nil
	return &c
}
