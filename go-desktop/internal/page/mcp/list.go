package mcp

// components/mcp-list.tsx.

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// list is page.McpList with this page's marks and its two selection modes.
func (v *view) list() {
	c := ui.Current()
	page.McpList(v.e.T, v.e.Agents(), v.shown(), v.stars.State().Data,
		func(key string) bool { return slices.Contains(v.marked(), key) },
		func(key string, ordered []string) { v.click(key, ordered, c.Modifiers()) })
}
