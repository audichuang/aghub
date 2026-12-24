package page

// The React app's connection error card, used for every failure that takes a
// page or a part of one.

import (
	"errors"
	"net/url"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// ErrorCard says what kind of failure, what failed and why, over actions.
func ErrorCard(kind, title, why string, actions func()) {
	ui.Column().Role(ui.RoleAlert).Style(
		s.Width(576), s.MaxWidth(s.Fill), s.Align(s.Stretch), s.NoShrink(true), s.Padding(kit.Space5), s.Radius(kit.Radius),
		s.Background(kit.Surface), s.BorderWidth(1), s.BorderColor(kit.Danger.Alpha(.3)), s.Shadow(kit.ShadowSm),
	).Children(func() {
		kit.Text(strings.ToUpper(kind), kit.TextXS, kit.LineXS, kit.Danger).Style(s.FontWeight(s.Medium))
		kit.Text(title, kit.TextLg, kit.LineLg, kit.Foreground).Style(s.FontWeight(s.Semibold), s.MarginTop(kit.Space1))
		kit.Text(why, kit.TextSm, 24, kit.Muted).Style(s.MarginTop(kit.Space2)).Selectable()
		ui.Row().Style(
			s.MarginTop(kit.Space5), s.PaddingTop(kit.Space4), s.Gap(kit.Space2), s.Justify(s.End), s.Align(s.Center),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Border),
		).Children(actions)
	})
}

// Reason drops the method and URL net/http puts around why nothing answered.
func Reason(err error) string {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err.Error()
	}
	return err.Error()
}
