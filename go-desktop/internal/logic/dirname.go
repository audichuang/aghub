package logic

import (
	"path"
	"strings"
)

// Dir is pathe.dirname, which the React app shows a location with: the backend
// sends Windows paths with backslashes, also after a "~/", and path.Dir alone
// cuts those at the wrong place.
func Dir(p string) string {
	return path.Dir(strings.ReplaceAll(p, `\`, "/"))
}
