package update

import "github.com/audichuang/aghub/go/internal/skill"

type verdict int

const (
	upToDate verdict = iota
	updateAvailable
	uncheckable // no local evidence
)

// judge compares the installed copy, else the lock's recorded hash, with
// upstream. current and available are set for updateAvailable.
func judge(stored *string, localComparison, upstreamRaw, upstreamComparison string) (v verdict, current, available string) {
	baseline, upstream := localComparison, upstreamComparison
	if baseline == "" {
		if skill.LockHashUnknown(stored) {
			return uncheckable, "", ""
		}
		baseline, upstream = *stored, upstreamRaw
	}
	if baseline != upstream {
		return updateAvailable, baseline, upstream
	}
	if localComparison == "" {
		return uncheckable, "", ""
	}
	return upToDate, "", ""
}
