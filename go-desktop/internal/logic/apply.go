package logic

// Applying many updates: lib/apply-all-outcome.ts, lib/batch-names.ts,
// lib/request-failure.ts, lib/bulk-errors.ts and hooks/use-apply-all-skill-updates.ts.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// ChunkNames splits names into apply-updates bodies.
func ChunkNames(names []string) [][]string {
	return slices.AppendSeq([][]string{}, slices.Chunk(names, api.MaxBatchNames))
}

// SendInBatches sends one chunk after the other; onChunk, if not nil, sees each
// answer even when a later one fails.
func SendInBatches[T any](names []string, send func([]string) ([]T, error), onChunk func([]T)) ([]T, error) {
	results := []T{}
	for _, chunk := range ChunkNames(names) {
		rows, err := send(chunk)
		if err != nil {
			return results, err
		}
		if onChunk != nil {
			onChunk(rows)
		}
		results = append(results, rows...)
	}
	return results, nil
}

// DescribeRequestFailure tells a refusal (the server did nothing) from a failure
// that proves nothing about what it did.
func DescribeRequestFailure(err error) (definite bool, description string) {
	var answered *api.HTTPError
	if errors.As(err, &answered) {
		return answered.Status < 500, answered.Error()
	}
	return false, ""
}

// SourceUpdateBatch is the pending updates of one source.
type SourceUpdateBatch struct {
	Source        string            `json:"source"`
	Names         []string          `json:"names"`
	Scope         string            `json:"scope"`
	ProjectRoot   *string           `json:"projectRoot"`
	JudgedCommits map[string]string `json:"judgedCommits,omitzero"`
}

// ApplyAllOutcome is what "update all" ends with.
type ApplyAllOutcome struct {
	Results     []api.ApplySkillUpdateResponse `json:"results"`
	Failures    []api.ApplySkillUpdateResponse `json:"failures"`
	Updated     int                            `json:"updated"`
	Unconfirmed bool                           `json:"unconfirmed"`
	// Failures the server refused without naming them.
	DefiniteFailureCount int    `json:"definiteFailureCount"`
	FailureDescription   string `json:"failureDescription,omitzero"`
}

// ApplyAll sends every batch through send, one request at a time, and stops at
// the first failed request. It returns false when there is nothing to send.
func ApplyAll(ctx context.Context, batches []SourceUpdateBatch, send func(context.Context, api.ApplySkillUpdatesRequest) (api.ApplySkillUpdatesResponse, error)) (ApplyAllOutcome, bool) {
	pending := filter(batches, func(b SourceUpdateBatch) bool { return len(b.Names) > 0 })
	if len(pending) == 0 {
		return ApplyAllOutcome{}, false
	}
	var results []api.ApplySkillUpdateResponse
	var err error
	for _, batch := range pending {
		_, err = SendInBatches(batch.Names, func(names []string) ([]api.ApplySkillUpdateResponse, error) {
			yes := true
			response, err := send(ctx, api.ApplySkillUpdatesRequest{
				Source: batch.Source, Names: names, Scope: batch.Scope,
				ProjectRoot: batch.ProjectRoot, Confirm: &yes,
				JudgedCommits: JudgedCommitsFor(batch.JudgedCommits, names),
			})
			return response.Results, err
		}, func(rows []api.ApplySkillUpdateResponse) { results = append(results, rows...) })
		if err != nil {
			break
		}
	}
	failures := filter(results, func(r api.ApplySkillUpdateResponse) bool { return !r.Success })
	out := ApplyAllOutcome{Results: results, Failures: failures, Updated: len(results) - len(failures)}
	if err != nil {
		definite, description := DescribeRequestFailure(err)
		out.Unconfirmed, out.FailureDescription = !definite, description
		if definite {
			out.DefiniteFailureCount = max(1, BatchedSkillCount(pending)-len(results))
		}
	}
	return out, true
}

// Translate is i18next's t over the app's own tables; count is nil unless the
// string takes one.
type Translate func(key string, count *int) string

// Toast is the one message "update all" raises.
type Toast struct {
	Kind        string `json:"kind"` // danger or success
	Title       string `json:"title"`
	Description string `json:"description,omitzero"`
	// Persistent stays until dismissed.
	Persistent bool `json:"persistent"`
}

// ApplyAllToast words an outcome.
func ApplyAllToast(o ApplyAllOutcome, t Translate) Toast {
	lines := mapped(o.Failures, func(f api.ApplySkillUpdateResponse) string {
		if f.Error != nil {
			return f.Name + ": " + *f.Error
		}
		return f.Name + ": " + t("unknownError", nil)
	})
	if o.FailureDescription != "" {
		lines = append(lines, o.FailureDescription)
	}
	description := strings.Join(lines, "\n")
	if o.Unconfirmed {
		title := ""
		if o.Updated > 0 {
			title = t("sourceUpdatePartialUnconfirmed", &o.Updated)
		} else {
			title = t("sourceUpdateUnconfirmed", nil)
		}
		return Toast{"danger", title, description, true}
	}
	switch failed := len(o.Failures) + o.DefiniteFailureCount; {
	case failed == 1:
		return Toast{"danger", t("sourceUpdateSomeFailedOne", &failed), description, true}
	case failed > 0:
		return Toast{"danger", t("sourceUpdateSomeFailedMany", &failed), description, true}
	}
	return Toast{Kind: "success", Title: t("sourceUpdatesApplied", &o.Updated)}
}

// BulkFailedItem is one refused item of a bulk action.
type BulkFailedItem struct {
	Name  string `json:"name"`
	Agent string `json:"agent,omitzero"`
	Error string `json:"error,omitzero"`
}

// BulkOperationError carries the items a bulk action could not do.
type BulkOperationError struct{ Failures []BulkFailedItem }

func (e *BulkOperationError) Error() string {
	return fmt.Sprintf("%d operations failed", len(e.Failures))
}

// BulkFailureItemsLabel names the first three failures.
func BulkFailureItemsLabel(failures []BulkFailedItem) (count int, items string) {
	previews := mapped(failures[:min(3, len(failures))], func(f BulkFailedItem) string {
		target := f.Name
		if f.Agent != "" {
			target += " (" + f.Agent + ")"
		}
		if f.Error != "" {
			target += ": " + f.Error
		}
		return target
	})
	items = strings.Join(previews, ", ")
	if rest := len(failures) - len(previews); rest > 0 {
		items += fmt.Sprintf(", +%d", rest)
	}
	return len(failures), items
}
