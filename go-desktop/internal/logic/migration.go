package logic

// lib/skill-migration.ts.

import (
	"slices"
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// MigrationBanner is whether to offer the migration, and for which skills.
type MigrationBanner struct {
	Visible bool                  `json:"visible"`
	Rows    []api.RepairReportDto `json:"rows"`
}

// MigrationBannerModel shows nothing unless the preview succeeded: a refetch
// that failed leaves old data behind, which must not count.
func MigrationBannerModel(preview api.RepairResponse, success bool) MigrationBanner {
	rows := []api.RepairReportDto{}
	if success {
		rows = append(rows, preview.Skills...)
	}
	return MigrationBanner{Visible: len(rows) > 0, Rows: rows}
}

// IsBlocked: repair leaves the skill as it is.
func IsBlocked(row api.RepairReportDto) bool {
	return row.Outcome == "refused" || row.Outcome == "failed"
}

// MigrationRowFacts is what one row of the preview may promise.
type MigrationFacts struct {
	Refused     bool     `json:"refused"`
	Master      *string  `json:"master"`
	LinkCount   int      `json:"linkCount"`
	UnlinkCount int      `json:"unlinkCount"`
	Fused       []string `json:"fused"`
}

func MigrationRowFacts(row api.RepairReportDto) MigrationFacts {
	if IsBlocked(row) {
		return MigrationFacts{Refused: true, Fused: []string{}}
	}
	return MigrationFacts{Master: &row.Master, LinkCount: len(row.Referrers), UnlinkCount: len(row.Unlinked), Fused: row.Fused}
}

type MigrationTotals struct {
	Migrating      int      `json:"migrating"`
	Linking        int      `json:"linking"`
	Tidying        int      `json:"tidying"`
	Refused        int      `json:"refused"`
	MasterParent   *string  `json:"masterParent"`
	TotalLinks     int      `json:"totalLinks"`
	MigratingLinks int      `json:"migratingLinks"`
	LinkingLinks   int      `json:"linkingLinks"`
	TotalUnlinked  int      `json:"totalUnlinked"`
	Fused          []string `json:"fused"`
}

func MigrationSummary(rows []api.RepairReportDto) MigrationTotals {
	var t MigrationTotals
	var fused []string
	for _, r := range rows {
		if IsBlocked(r) {
			t.Refused++
			continue
		}
		if r.Outcome == "migrated" {
			t.Migrating++
			t.MigratingLinks += len(r.Referrers)
			if t.MasterParent == nil {
				parent := r.Master
				if cut := strings.LastIndexAny(parent, `/\`); cut > 0 {
					parent = parent[:cut]
				}
				t.MasterParent = &parent
			}
		} else if len(r.Referrers) > 0 {
			t.Linking++
			t.LinkingLinks += len(r.Referrers)
		}
		if len(r.Unlinked) > 0 {
			t.Tidying++
		}
		t.TotalLinks += len(r.Referrers)
		t.TotalUnlinked += len(r.Unlinked)
		fused = append(fused, r.Fused...)
	}
	t.Fused = union(fused)
	slices.Sort(t.Fused)
	return t
}

// MigrationMessage is a translation key and its numbers.
type MigrationMessage struct {
	Key      string `json:"key"`
	Count    int    `json:"count,omitzero"`
	Links    int    `json:"links,omitzero"`
	Migrated int    `json:"migrated,omitzero"`
	Linked   int    `json:"linked,omitzero"`
	Tidied   int    `json:"tidied,omitzero"`
}

// MigrationToastMessage words what a repair did.
func MigrationToastMessage(skills []api.RepairReportDto) MigrationMessage {
	t := MigrationSummary(skills)
	switch {
	case t.Migrating > 0 && t.Tidying > 0:
		return MigrationMessage{Key: "skillLayoutMigratedAndTidied", Migrated: t.Migrating, Tidied: t.Tidying}
	case t.Migrating > 0:
		return MigrationMessage{Key: "skillLayoutMigrated", Count: t.Migrating}
	case t.Linking > 0 && t.Tidying > 0:
		return MigrationMessage{Key: "skillLayoutLinkedAndTidied", Linked: t.Linking, Tidied: t.Tidying}
	case t.Linking > 0:
		return MigrationMessage{Key: "skillLayoutSummaryLinkedDone", Count: t.Linking, Links: t.LinkingLinks}
	case t.Tidying > 0:
		return MigrationMessage{Key: "skillLayoutSummaryTidiedDone", Count: t.Tidying}
	}
	return MigrationMessage{Key: "skillLayoutNothingToMigrate"}
}

// RepairScope is what the confirm button sends: the names, nil for a bulk run.
// picked nil means nothing was unticked; an empty names stays empty.
func RepairScope(preview, lastRun []api.RepairReportDto, picked []string) (names []string, count int) {
	done := map[string]bool{}
	for _, r := range lastRun {
		done[r.Name] = done[r.Name] || !IsBlocked(r)
	}
	selectable := filter(preview, func(r api.RepairReportDto) bool { return !IsBlocked(r) && !done[r.Name] })
	names = []string{}
	for _, r := range selectable {
		if picked == nil || slices.Contains(picked, r.Name) {
			names = append(names, r.Name)
		}
	}
	count = len(names)
	if count > 0 && count == len(selectable) {
		names = nil
	}
	return names, count
}
