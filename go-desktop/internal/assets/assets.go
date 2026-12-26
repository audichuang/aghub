// Package assets embeds what gen/gen.mjs took from the React app.
package assets

import "embed"

//go:embed locales icons
var FS embed.FS
