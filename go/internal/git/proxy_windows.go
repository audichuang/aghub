package git

import "golang.org/x/sys/windows/registry"

func systemProxy() SystemProxy {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return SystemProxy{}
	}
	defer key.Close()
	text := func(name string) string {
		value, _, _ := key.GetStringValue(name)
		return value
	}
	enabled, _, _ := key.GetIntegerValue("ProxyEnable")
	return parseWinINET(enabled == 1, text("ProxyServer"), text("ProxyOverride"), text("AutoConfigURL"))
}
