package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TwoLineTip gives anchor a tooltip of a label over a fainter detail, centered
// above it.
func TwoLineTip(anchor ui.Element, label, detail string) {
	ui.TooltipBase(anchor, label+"\n"+detail, func(tip ui.Element) {
		tip.Style(
			s.Direction(s.Vertical), s.Gap(Space0_5), s.Padding(Space2), s.Radius(RadiusField), s.MaxWidth(320),
			s.Background(Overlay), s.Shadow(OverlayShadow), s.Align(s.Start),
		)
		Text(label, TextXS, LineXS, Foreground)
		Text(detail, TextXS, LineXS, Foreground).Style(s.Opacity(.7))
	})
	anchor.TooltipPlacement(ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 3})
}
