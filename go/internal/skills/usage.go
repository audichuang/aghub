package skills

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

// Usage is one installed Claude skill and how often Claude Code dispatched it.
type Usage struct {
	Name  string `json:"name"`
	Count uint64 `json:"usage_count"`
	// LastUsed is epoch milliseconds, nil if never used.
	LastUsed *int64 `json:"last_used_at"`
}

// ClaudeUsage joins the installed global Claude skills with the skillUsage
// counter of ~/.claude.json, least used first.
func ClaudeUsage(installed []model.Skill) []Usage {
	var counts map[string]Usage
	if home := paths.Home(); home != "" {
		counts = readUsage(paths.Join(home, ".claude.json"))
	}
	rows := []Usage{}
	for _, s := range installed {
		row := counts[s.Name]
		row.Name = s.Name
		rows = append(rows, row)
	}
	slices.SortStableFunc(rows, func(a, b Usage) int {
		return cmp.Or(cmp.Compare(a.Count, b.Count), strings.Compare(a.Name, b.Name))
	})
	return rows
}

// readUsage is best-effort: an unreadable file is no counts, and a malformed
// entry is skipped so it cannot zero the others.
func readUsage(path string) map[string]Usage {
	data, err := paths.ReadFile(path)
	if err != nil {
		return nil
	}
	_, text := jsonc.CutMark(string(data))
	value, err := jsonc.Decode([]byte(text), nil)
	if err != nil {
		return nil
	}
	root, _ := value.(*jsonc.Object)
	used, _ := root.Get("skillUsage")
	entries, ok := used.(*jsonc.Object)
	if !ok {
		return nil
	}
	out := map[string]Usage{}
	for name, entry := range entries.All() {
		if usage, ok := decodeUsage(entry); ok {
			out[name] = usage
		}
	}
	return out
}

// decodeUsage reads {usageCount, lastUsedAt}, or the two as a list, which
// serde also accepts.
func decodeUsage(entry any) (usage Usage, ok bool) {
	var count, last any = jsonc.Number("0"), nil
	switch e := entry.(type) {
	case *jsonc.Object:
		if v, set := e.Get("usageCount"); set {
			count = v
		}
		last, _ = e.Get("lastUsedAt")
	case []any:
		if len(e) != 2 {
			return usage, false
		}
		count, last = e[0], e[1]
	default:
		return usage, false
	}
	n, isNumber := count.(jsonc.Number)
	if !isNumber {
		return usage, false
	}
	var err error
	if usage.Count, err = strconv.ParseUint(string(n), 10, 64); err != nil {
		return usage, false
	}
	if last != nil {
		n, isNumber := last.(jsonc.Number)
		if !isNumber {
			return usage, false
		}
		at, err := strconv.ParseInt(string(n), 10, 64)
		if err != nil {
			return usage, false
		}
		usage.LastUsed = &at
	}
	return usage, true
}
