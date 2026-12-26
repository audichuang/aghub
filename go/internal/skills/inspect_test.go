package skills

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

// A check that cannot run refuses, and says why. Asked directly: a folder that
// cannot be listed is refused by the hashing before it gets here.
func TestInspectThatCannotRun(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent")
	for _, had := range []string{"", t.TempDir()} {
		err := Mutation{}.inspect("x", had, absent)
		var f *FindingsError
		var wire *model.Error
		if !errors.As(err, &f) || f.Cause == nil || !errors.As(err, &wire) || wire.Code != CodeAuditFailed || !strings.Contains(err.Error(), "--accept-findings") {
			t.Fatal(err)
		}
	}
	if err := (Mutation{AcceptFindings: true}).inspect("x", "", absent); err != nil {
		t.Fatal(err)
	}
}
