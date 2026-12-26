package page

// A read that failed, where the React pages show their empty state instead.

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// LoadError says what failed and offers to read it again.
func LoadError(e *Env, reason string, retry func()) ui.Element {
	return kit.Notice(kit.NoticeOptions{
		Status: kit.StatusDanger, Title: e.T.T("errorBoundaryTitle"), Description: reason,
		Action: func() { kit.Button(kit.Secondary, kit.ButtonSm, "", e.T.T("retry"), retry) },
	}).Style(s.MaxWidth(520))
}
