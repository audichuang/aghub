package kit

import (
	s "github.com/egoist/mygo/style"
	"golang.org/x/sys/windows"
)

var getSysColor = windows.NewLazySystemDLL("user32.dll").NewProc("GetSysColor")

// systemContrast reads the colors of the contrast theme that is on.
func systemContrast() *contrastColors {
	read := func(index uintptr) s.Color {
		v, _, _ := getSysColor.Call(index)
		return s.RGB(uint8(v), uint8(v>>8), uint8(v>>16))
	}
	// COLOR_WINDOW, COLOR_WINDOWTEXT, COLOR_HIGHLIGHT, COLOR_HIGHLIGHTTEXT.
	return &contrastColors{read(5), read(8), read(13), read(14)}
}
