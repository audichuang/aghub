package kit

import s "github.com/egoist/mygo/style"

// InvalidOutline is Field's red outline, for an input whose label row Field
// cannot draw.
func InvalidOutline(invalid func() bool) s.Attr { return invalidLook(invalid) }
