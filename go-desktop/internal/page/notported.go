package page

import (
	s "github.com/egoist/mygo/style"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// NotPorted stands where a page that is still to be ported will be. titleKey is
// the page's string in the locale tables.
func NotPorted(e *Env, titleKey string) {
	kit.Centered().Style(s.PaddingX(kit.Space6), s.Grow(1)).Children(func() {
		kit.Text(e.T.T(titleKey), kit.TextLg, kit.LineLg, kit.Foreground).Style(s.FontWeight(s.Semibold)) //keys: projects
		// Not in the locale tables: it goes with the last ported page.
		kit.Text("Not ported yet", kit.TextSm, kit.LineSm, kit.Muted)
	})
}
