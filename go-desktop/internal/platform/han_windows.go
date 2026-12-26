package platform

import (
	mygo "github.com/egoist/mygo"
	"golang.org/x/sys/windows/registry"
)

// userLanguages are the display languages, then those of the profile, which
// lists a language added without its language pack too.
func userLanguages() []string {
	tags := mygo.App.PreferredLanguages()
	key, err := registry.OpenKey(registry.CURRENT_USER, `Control Panel\International\User Profile`, registry.QUERY_VALUE)
	if err != nil {
		return tags
	}
	defer key.Close()
	profile, _, err := key.GetStringsValue("Languages")
	if err != nil {
		return tags
	}
	return append(tags, profile...)
}
