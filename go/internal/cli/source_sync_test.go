package cli

import (
	"slices"
	"testing"

	"github.com/audichuang/aghub/go/internal/skills"
	"github.com/audichuang/aghub/go/internal/update"
)

func TestNarrowByName(t *testing.T) {
	rows := []update.SkillDiff{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	kept, unknown := narrowByName(rows, []string{"c", "nope", "a"})
	if len(kept) != 2 || kept[0].Name != "a" || kept[1].Name != "c" || !slices.Equal(unknown, []string{"nope"}) {
		t.Fatal(kept, unknown)
	}
	if kept, unknown := narrowByName(rows, []string{"x"}); len(kept) != 0 || !slices.Equal(unknown, []string{"x"}) {
		t.Fatal(kept, unknown)
	}
}

// The failures parity cannot provoke: they need the lock to move mid-fetch.
func TestResyncRowError(t *testing.T) {
	for _, c := range []struct {
		err           error
		message, code string
	}{
		{update.ErrSourceAppeared, "skill appeared in the lock while this sync was fetching; nothing was written", "SKILL_SOURCE_CHANGED_DURING_FETCH"},
		{update.ErrSourceMismatch, "the fetched source or skill path does not match what 'k' is locked to; nothing was written", "SKILL_SOURCE_MISMATCH"},
		{update.ErrInvalidSkillPath, "locked skillPath was not found in source", "SKILL_PATH_NOT_FOUND"},
		{&skills.ResyncError{Code: skills.CodeSourceChanged, Message: "moved"}, "moved", "SKILL_SOURCE_CHANGED_DURING_FETCH"},
		{&skills.ResyncError{Code: "SKILL_NOT_INSTALLED"}, "skill 'k' is locked but no installed copy was found", "SKILL_NOT_INSTALLED"},
	} {
		if message, code := resyncRowError("k", c.err); message != c.message || code != c.code {
			t.Errorf("%v: %q %q", c.err, message, code)
		}
	}
}
