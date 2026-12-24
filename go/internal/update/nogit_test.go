package update

import (
	"errors"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
)

// An intentional difference: Rust has git built in, this build runs the
// installed one and has to say so when there is none.
func TestMissingGitSaysToInstallIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	cache := t.TempDir()
	d := Deps{
		Token:         func(string) string { return "" },
		NewRepository: func() *Repository { return NewRepository(cache, output.Log{}) },
	}
	_, err := d.PlanSync("https://fixture.invalid/o/r.git", model.WriteScope{}, nil)
	var refused *Refusal
	if !errors.As(err, &refused) || refused.Kind != FetchFailed || !strings.Contains(refused.Detail, "git has to be installed") {
		t.Fatalf("got %#v (%v)", refused, err)
	}
}
