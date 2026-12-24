// Package skillssh is the skills.sh pages (pages/skills-sh): /skills-sh and
// /skills-sh/search?q=, which r.Match and r.Query("q") tell apart.
package skillssh

import (
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// View makes the page.
func View(e *page.Env, r *ui.Route) { page.NotPorted(e, "skillsSh") }
