package settings

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// Not `cmd /c ver`, which would flash a console.
func osVersion() string {
	v := windows.RtlGetVersion()
	return fmt.Sprintf("Microsoft Windows [Version %d.%d.%d]", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}
