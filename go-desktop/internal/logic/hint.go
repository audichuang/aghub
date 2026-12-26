package logic

import (
	"math"
	"slices"
	"strconv"
	"time"
)

// HintsKey is where Hints is kept.
const HintsKey = "hints"

// Hints is which hints the user does not want.
type Hints struct {
	Off       bool     `json:"off,omitzero"`
	Dismissed []string `json:"dismissed,omitempty"`
}

// Shows reports that the hint id may show.
func (h Hints) Shows(id string) bool { return !h.Off && !slices.Contains(h.Dismissed, id) }

// OnlyAgent is the agent that alone holds the most skills, and how many, given
// the agents of each skill. It is "" for fewer than five: a few skills of one
// agent are on purpose.
func OnlyAgent(holders [][]string) (agent string, count int) {
	alone := map[string]int{}
	for _, h := range holders {
		if len(h) == 1 {
			alone[h[0]]++
		}
	}
	for id, n := range alone {
		if n >= 5 && (n > count || n == count && id < agent) {
			agent, count = id, n
		}
	}
	return agent, count
}

// SpeedHintKey is where the time the hint was last shown is kept.
const SpeedHintKey = "credentialSpeedHintShownAt"

// HintSource is what the hint looks at in a source.
type HintSource struct {
	SourceType       string `json:"sourceType"`
	CredentialStatus string `json:"credentialStatus,omitzero"`
}

// HintStorage keeps one string per key.
type HintStorage interface {
	GetItem(key string) (value string, ok bool, err error)
	SetItem(key, value string) error
}

// ClaimCredentialSpeedHint reports whether to show the hint now, at most once a
// week, and records that it was. A storage failure shows nothing.
func ClaimCredentialSpeedHint(sources []HintSource, now time.Time, storage HintStorage) bool {
	if !slices.ContainsFunc(sources, func(s HintSource) bool {
		return s.SourceType == "github" && (s.CredentialStatus == "missing" || s.CredentialStatus == "notRequired")
	}) {
		return false
	}
	raw, ok, err := storage.GetItem(SpeedHintKey)
	if err != nil {
		return false
	}
	ms := now.UnixMilli()
	if ok {
		if last := number(raw); !math.IsInf(last, 0) && float64(ms)-last < float64((7*24*time.Hour).Milliseconds()) {
			return false
		}
	}
	return storage.SetItem(SpeedHintKey, strconv.FormatInt(ms, 10)) == nil
}
