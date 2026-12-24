package logic

// pages/skills-sh (installed-set.ts, featured.ts, hooks/use-skill-install.ts),
// lib/install-utils.ts and hooks/use-last-skill-check.ts.

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// InstalledKey keys a skill on the lock's spelling of its source: a GitHub one
// is "owner/repo" there and "github/owner/repo" on skills.sh.
func InstalledKey(source, name string) string {
	return strings.TrimPrefix(source, "github/") + "|" + name
}

type FeaturedSkill struct {
	Name     string `json:"name"`
	Slug     string `json:"slug"`
	Summary  string `json:"summary"`
	Source   string `json:"source"`
	Author   string `json:"author,omitzero"`
	Installs *int64 `json:"installs,omitzero"`
}

var installSource = regexp.MustCompile(`^github/[^/]+/[^/]+$`)

func IsInstallShapedSource(source string) bool {
	return installSource.MatchString(source) && !strings.Contains(source, "/tree/")
}

// ParseFeaturedCatalog reads the shipped catalog, refusing it whole for one bad
// entry.
func ParseFeaturedCatalog(raw []byte) ([]FeaturedSkill, error) {
	var file struct {
		Skills []any `json:"skills"`
	}
	if err := json.Unmarshal(raw, &file); err != nil || file.Skills == nil {
		return nil, errors.New("featured catalog must have a skills array")
	}
	out := []FeaturedSkill{}
	for _, entry := range file.Skills {
		m, ok := entry.(map[string]any)
		if !ok {
			return nil, errors.New("featured catalog entry must be an object")
		}
		var s FeaturedSkill
		for key, to := range map[string]*string{"name": &s.Name, "slug": &s.Slug, "summary": &s.Summary, "source": &s.Source} {
			if *to, _ = m[key].(string); trim(*to) == "" {
				return nil, fmt.Errorf("featured catalog entry missing %s", key)
			}
		}
		if !IsInstallShapedSource(s.Source) {
			return nil, fmt.Errorf("featured catalog entry %s has non-install source: %s", s.Name, s.Source)
		}
		s.Author, _ = m["author"].(string)
		if installs, ok := m["installs"].(float64); ok {
			n := int64(installs)
			s.Installs = &n
		}
		out = append(out, s)
	}
	return out, nil
}

func AsMarketSkill(s FeaturedSkill) api.MarketSkill {
	m := api.MarketSkill{Name: s.Name, Slug: s.Slug, Source: s.Source}
	if s.Installs != nil {
		m.Installs = *s.Installs
	}
	if s.Author != "" {
		m.Author = &s.Author
	}
	return m
}

// InstallResult is one agent's line of an install dialog: pending, success or
// error.
type InstallResult struct {
	AgentID     string `json:"agentId"`
	DisplayName string `json:"displayName"`
	Status      string `json:"status"`
	Error       string `json:"error,omitzero"`
}

func PendingInstalls(selected []string, agents []api.AgentInfo) []InstallResult {
	return mapped(selected, func(id string) InstallResult {
		name := id
		if i := slices.IndexFunc(agents, func(a api.AgentInfo) bool { return a.ID == id }); i >= 0 {
			name = agents[i].DisplayName
		}
		return InstallResult{AgentID: id, DisplayName: name, Status: "pending"}
	})
}

// SettleInstalls reads each agent's outcome; failed is the text for a refusal
// without one.
func SettleInstalls(pending []InstallResult, response api.InstallSkillResponse, err error, failed string) []InstallResult {
	return mapped(pending, func(r InstallResult) InstallResult {
		ok, message := response.Success, failed
		if i := slices.IndexFunc(response.Agents, func(a api.GitInstallResultEntry) bool { return a.Agent == r.AgentID }); i >= 0 {
			ok = response.Agents[i].Success
			if e := response.Agents[i].Error; e != nil {
				message = *e
			}
		}
		if err != nil {
			ok, message = false, err.Error()
		}
		r.Status, r.Error = "success", ""
		if !ok {
			r.Status, r.Error = "error", message
		}
		return r
	})
}

// LastSkillCheck is what the scheduled `check --write-result` leaves behind.
type LastSkillCheck struct {
	StartedAt       string `json:"startedAt,omitzero"`
	FinishedAt      string `json:"finishedAt,omitzero"`
	UpdateAvailable int    `json:"updateAvailable,omitzero"`
	Failed          int    `json:"failed,omitzero"`
	NeedsAuth       int    `json:"needsAuth,omitzero"`
	Skipped         int    `json:"skipped,omitzero"`
}

// BackgroundUpdateNews is the number of updates the scheduled run found after the
// app last looked (the zero time: never), 0 to hide the banner.
func BackgroundUpdateNews(last *LastSkillCheck, appChecked time.Time) int {
	if last == nil || last.UpdateAvailable <= 0 {
		return 0
	}
	finished, err := time.Parse(time.RFC3339Nano, last.FinishedAt)
	if err != nil || !appChecked.IsZero() && finished.UnixMilli() <= appChecked.UnixMilli() {
		return 0
	}
	return last.UpdateAvailable
}

// ValidProviderID keeps current while a provider has it.
func ValidProviderID(current string, ids []string, fallback string) string {
	if slices.Contains(ids, current) {
		return current
	}
	return fallback
}
