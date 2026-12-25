package skills

import (
	"errors"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

// transfer.rs delete_row_result_maps_each_verdict.
func TestDeleteResultMapsEachVerdict(t *testing.T) {
	shared := func(model.AgentType, []string) error { return errors.New("shared") }
	result := func(rows ...RemovalRow) error {
		return RemovalResponse{Rows: rows}.DeleteResult("x", model.Cursor, shared)
	}
	row := func(kind verdictKind) RemovalRow {
		return RemovalRow{Agent: model.Cursor, verdict: verdict{kind: kind, reason: "r"}}
	}
	for _, kind := range []verdictKind{verdictRemoved, verdictKept, verdictPartial, verdictLockOnly} {
		if err := result(row(kind)); err != nil {
			t.Errorf("verdict %d: %v", kind, err)
		}
	}
	for _, err := range []error{result(absentRow(model.Cursor)), result()} {
		if !notFound(err) {
			t.Errorf("want not found: %v", err)
		}
	}
	if err := result(errorRow(model.Cursor, model.InvalidConfig("boom"))); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Error(err)
	}
	if err := result(row(verdictRefused)); wireCode(err) != "UNSUPPORTED_OPERATION" {
		t.Error(err)
	}
}
