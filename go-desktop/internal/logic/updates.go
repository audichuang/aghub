package logic

// lib/skill-update-batches.ts, lib/skill-group-status.ts and
// lib/source-coordinate.ts.

import (
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// SourceCoordinate is how a source is named to the server: its URL when the
// lock records one.
func SourceCoordinate(source, sourceURL string) string {
	if sourceURL != "" {
		return sourceURL
	}
	return source
}

// LockSource is what the lock records about where a skill came from.
type LockSource struct {
	Name      string `json:"name"`
	Source    string `json:"source"`
	SourceURL string `json:"sourceUrl"`
}

// GroupedUpdates splits the rows of an update check by what can be done.
type GroupedUpdates struct {
	Batches    []SourceUpdateBatch `json:"batches"`
	Renamed    []string            `json:"renamed"`
	Unresolved []string            `json:"unresolved"`
}

// GroupUpdatesBySource batches the available updates by source, in order of
// first appearance.
func GroupUpdatesBySource(statuses []api.SkillUpdateResponse, lock []LockSource, scope string, projectRoot *string) GroupedUpdates {
	byName := map[string]LockSource{}
	for _, e := range lock {
		if _, ok := byName[e.Name]; !ok {
			byName[e.Name] = e
		}
	}
	out := GroupedUpdates{Batches: []SourceUpdateBatch{}, Renamed: []string{}, Unresolved: []string{}}
	at := map[string]int{}
	for _, s := range statuses {
		switch s.Status {
		case "renamed":
			out.Renamed = append(out.Renamed, s.Name)
			continue
		case "updateAvailable":
		default:
			continue
		}
		e := byName[s.Name]
		source := SourceCoordinate(e.Source, e.SourceURL)
		if source == "" {
			out.Unresolved = append(out.Unresolved, s.Name)
			continue
		}
		i, ok := at[source]
		if !ok {
			i = len(out.Batches)
			at[source] = i
			out.Batches = append(out.Batches, SourceUpdateBatch{Source: source, Scope: scope, ProjectRoot: projectRoot})
		}
		batch := &out.Batches[i]
		batch.Names = append(batch.Names, s.Name)
		if s.JudgedCommit != nil && *s.JudgedCommit != "" {
			if batch.JudgedCommits == nil {
				batch.JudgedCommits = map[string]string{}
			}
			batch.JudgedCommits[s.Name] = *s.JudgedCommit
		}
	}
	for i := range out.Batches {
		sortLocale(out.Batches[i].Names)
	}
	sortLocale(out.Renamed)
	sortLocale(out.Unresolved)
	return out
}

func BatchedSkillCount(batches []SourceUpdateBatch) int {
	n := 0
	for _, b := range batches {
		n += len(b.Names)
	}
	return n
}

// JudgedCommitsFor is the judged commits of one chunk, nil when there are none.
func JudgedCommitsFor(judged map[string]string, names []string) map[string]string {
	var chunk map[string]string
	for _, name := range names {
		if commit, ok := judged[name]; ok {
			if chunk == nil {
				chunk = map[string]string{}
			}
			chunk[name] = commit
		}
	}
	return chunk
}

// UncheckableReason is why a whole group could not be checked: none, auth, or
// other with the reason.
type UncheckableReason struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason,omitzero"`
}

// SharedUncheckableReason is set only when every name is uncheckable for the
// same reason.
func SharedUncheckableReason(names []string, statuses map[string]api.SkillUpdateResponse) UncheckableReason {
	none := UncheckableReason{Kind: "none"}
	if len(names) == 0 {
		return none
	}
	reason := statuses[names[0]].Reason
	for _, name := range names {
		if s := statuses[name]; s.Status != "uncheckable" || s.Reason != reason {
			return none
		}
	}
	if reason == "auth" {
		return UncheckableReason{Kind: "auth"}
	}
	return UncheckableReason{"other", reason}
}

// UncheckableTooltipKey is the translation key of a reason.
func UncheckableTooltipKey(reason string) string {
	switch reason {
	case "ssh", "unsupportedScheme":
		return "skillUncheckableUnsupported"
	case "auth", "network", "zip", "local", "noPath", "notUpstream", "timeout", "ambiguousHost", "diskFull":
		return "skillUncheckable" + strings.ToUpper(reason[:1]) + reason[1:]
	}
	return "skillUncheckableGeneric"
}

type UncheckableItem struct {
	Name      string `json:"name"`
	ReasonKey string `json:"reasonKey"`
}

type UncheckableList struct {
	Items []UncheckableItem `json:"items"`
	More  int               `json:"more"`
}

// UncheckableDetails lists the first limit uncheckable rows, 3 in the app.
func UncheckableDetails(rows []api.SkillUpdateResponse, limit int) UncheckableList {
	seen := map[UncheckableItem]bool{}
	all := []UncheckableItem{}
	for _, row := range rows {
		if row.Status != "uncheckable" {
			continue
		}
		item := UncheckableItem{row.Name, UncheckableTooltipKey(row.Reason)}
		if !seen[item] {
			seen[item] = true
			all = append(all, item)
		}
	}
	return UncheckableList{all[:min(limit, len(all))], max(0, len(all)-limit)}
}
