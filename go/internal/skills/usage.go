package skills

import (
	"cmp"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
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
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	value, err := lock.ParseJSON(data)
	if err != nil {
		return nil
	}
	root, ok := value.(*lock.Object)
	if !ok {
		return nil
	}
	entries, ok := root.Values["skillUsage"].(*lock.Object)
	if !ok {
		return nil
	}
	out := map[string]Usage{}
	for name, entry := range entries.Values {
		if usage, ok := decodeUsage(entry); ok {
			out[name] = usage
		}
	}
	return out
}

// decodeUsage reads {usageCount, lastUsedAt}, or the two as a list, which
// serde also accepts.
func decodeUsage(entry any) (usage Usage, ok bool) {
	var count, last any = json.Number("0"), nil
	switch e := entry.(type) {
	case *lock.Object:
		if v, set := e.Values["usageCount"]; set {
			count = v
		}
		last = e.Values["lastUsedAt"]
	case []any:
		if len(e) != 2 {
			return usage, false
		}
		count, last = e[0], e[1]
	default:
		return usage, false
	}
	n, isNumber := count.(json.Number)
	if !isNumber {
		return usage, false
	}
	var err error
	if usage.Count, err = strconv.ParseUint(string(n), 10, 64); err != nil {
		return usage, false
	}
	if last != nil {
		n, isNumber := last.(json.Number)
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
