package page

import (
	"maps"
	"unsafe"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
)

// SetLanguage swaps the strings behind every copy of t for those of tag. The
// window and its model each hold a copy of the table, sharing its maps, and
// i18n has no way to change them, hence the layout cast. The view has to be
// made anew afterwards, and it has to run on the UI thread.
//
// shortcut: a goroutine calling T during the swap would race; move this into
// internal/i18n as a locked method once that package may be edited.
func SetLanguage(t i18n.Table, tag string) {
	type layout struct{ own, fallback map[string]string }
	from := i18n.Load(tag)
	to := (*layout)(unsafe.Pointer(&t)).own
	clear(to)
	maps.Copy(to, (*layout)(unsafe.Pointer(&from)).own)
}
