package skills

// Ports of the tests of dto/removal.rs, and of the batch.rs tests that pin how
// rows fold into a view.

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

// viewOf is the single-agent view of one outcome.
func viewOf(t *testing.T, out removalOutcome, dryRun bool) RemovalView {
	t.Helper()
	resp := RemovalResponse{Rows: []RemovalRow{rowFrom(model.Claude, out, dryRun)}}
	got, err := resp.Single("foo", dryRun)
	if err != nil {
		t.Fatal(err)
	}
	return got.RemovalView
}

func ran(executed bool, paths ...string) removalOutcome {
	return removalOutcome{plan: removalPlan{paths: paths}, executed: executed}
}

func wire(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRemovalViewDryRunSetsFlagsAndNoDeletedPath(t *testing.T) {
	got := wire(t, viewOf(t, ran(false, "/a/foo"), true))
	if got["dry_run"] != true || got["executed"] != false || got["deleted_path"] != nil {
		t.Errorf("%v", got)
	}
}

func TestExecutedOutcomeSetsDeletedPathToFirst(t *testing.T) {
	got := wire(t, viewOf(t, ran(true, "/a/foo"), false))
	if got["executed"] != true || got["dry_run"] != false || got["deleted_path"] != "/a/foo" {
		t.Errorf("%v", got)
	}
}

func TestExecutedOutcomeWithNoPathsHasNullDeletedPath(t *testing.T) {
	if got := viewOf(t, ran(true), false); got.DeletedPath != nil {
		t.Errorf("%v", *got.DeletedPath)
	}
}

func TestPreviewAndAbsentAreMachineDistinguishable(t *testing.T) {
	preview, absent := viewOf(t, ran(false), true), viewOf(t, ran(false), false)
	if preview.Outcome != removalPreview || absent.Outcome != removalAbsent || !preview.DryRun || absent.DryRun {
		t.Errorf("%+v vs %+v", preview, absent)
	}
	if removed := viewOf(t, ran(true, "/a/foo"), false); removed.Outcome != removalRemoved || removed.DryRun {
		t.Errorf("%+v", removed)
	}
}

func TestARunWhoseDeletesAllFailedIsNotReportedAsRemoved(t *testing.T) {
	failed := removalOutcome{plan: removalPlan{skipped: []string{"/a/locked"}}, executed: true,
		failed: []string{"/a/locked"}, verdict: verdict{kind: verdictPartial}}
	if got := viewOf(t, failed, false); got.Outcome != removalPartial || got.Success {
		t.Errorf("%+v", got)
	}
	if got := viewOf(t, ran(true, "/a/foo"), false); got.Outcome != removalRemoved || !got.Success {
		t.Errorf("%+v", got)
	}
}

// Also batch.rs test_row_outcome_matches_removal_view_outcome_for_all_variants.
func TestAKeptSharedMasterIsNotARemovalOrAPreview(t *testing.T) {
	kept := removalOutcome{plan: removalPlan{skipped: []string{"/a/.agents/skills/shared"}, masterKept: true},
		verdict: verdict{kind: verdictKept}}
	refusedWithPaths := kept
	refusedWithPaths.plan.paths = []string{"/a/.opencode/skills/mover"}
	refusedWithPaths.verdict = verdict{kind: verdictRefused, reason: "still served"}
	for _, dryRun := range []bool{true, false} {
		for _, out := range []removalOutcome{kept, refusedWithPaths} {
			if got := rowFrom(model.Claude, out, dryRun).outcome; got != removalKept {
				t.Errorf("dryRun=%t: %s", dryRun, got)
			}
		}
	}
	own := ran(true, "/a/.claude/skills/shared")
	if got := viewOf(t, own, false).Outcome; got != removalRemoved {
		t.Errorf("removing its own link is a removal: %s", got)
	}
}

func TestNeedsConfirmAndSkippedPathsMapThrough(t *testing.T) {
	out := removalOutcome{plan: removalPlan{paths: []string{"/a/foo"}, skipped: []string{"/a/master"}, needsConfirm: true}}
	got := viewOf(t, out, true)
	if !got.NeedsConfirm || !slices.Equal(got.Skipped, []string{"/a/master"}) || got.DeletedPath != nil {
		t.Errorf("%+v", got)
	}
}

// batch.rs test_to_single_view_on_partial_row_projects_success_false and
// test_to_single_view_dry_run_propagates_plan_error.
func TestSingleViewOfAFailedRow(t *testing.T) {
	partial := RemovalRow{Agent: model.Claude, verdict: verdict{kind: verdictPartial}, outcome: removalPartial,
		Err: model.InvalidConfig("some path failed"), paths: []string{"/a/b"}, executed: true}
	got, err := RemovalResponse{Rows: []RemovalRow{partial}}.Single("s", false)
	if err != nil || got.Success || got.Outcome != removalPartial || !slices.Equal(got.Paths, []string{"/a/b"}) {
		t.Errorf("%+v, %v", got, err)
	}
	broken := errorRow(model.Cursor, model.Unsupported("repair needed"))
	if _, err := (RemovalResponse{Rows: []RemovalRow{broken}}).Single("s", true); wireCode(err) != model.CodeUnsupportedOperation {
		t.Errorf("a dry run must propagate the plan error: %v", err)
	}
}
