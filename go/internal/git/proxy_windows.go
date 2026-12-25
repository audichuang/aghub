package git

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var winHTTPUserProxy = winhttp.NewProc("WinHttpGetIEProxyConfigForCurrentUser")

// systemProxy is what the Settings app or a group policy sets, for the user or for
// the whole machine: Windows picks, as it does for the browsers.
func systemProxy() SystemProxy {
	var config struct {
		detect             int32
		pac, proxy, bypass *uint16
	}
	if _, err := winCall(winHTTPUserProxy, uintptr(unsafe.Pointer(&config))); err != nil {
		return SystemProxy{}
	}
	proxy := takeUTF16(config.proxy)
	p := parseWinINET(proxy != "", proxy, takeUTF16(config.bypass), takeUTF16(config.pac))
	p.Detect = config.detect != 0
	return p
}

// takeUTF16 reads a string WinHTTP allocated, and frees it.
func takeUTF16(s *uint16) string {
	text := windows.UTF16PtrToString(s)
	if s != nil {
		globalFree.Call(uintptr(unsafe.Pointer(s)))
	}
	return text
}
