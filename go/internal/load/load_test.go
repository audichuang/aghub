package load

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
)

func TestManagedDropsDisabledAgents(t *testing.T) {
	data := t.TempDir()
	t.Setenv("AGHUB_DATA_DIR", data)
	// Only the project scope, so the real home is never read.
	root := t.TempDir()
	var stderr strings.Builder
	log := output.Log{W: &stderr}
	count := func() int { return len(Managed(model.ProjectOnly, root, log)) }
	all := len(All(model.ProjectOnly, root, log))
	selection := func(content string) {
		if err := os.WriteFile(filepath.Join(data, "agents.json"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	selection(`{"disabled":["claude"]}`)
	if got := count(); got != all-1 {
		t.Errorf("Managed = %d agents, want %d", got, all-1)
	}
	selection("nope")
	if got := count(); got != all || !strings.Contains(stderr.String(), "warning: ignoring unreadable agent settings in ") {
		t.Errorf("an unreadable selection manages everyone and warns: %d %q", got, stderr.String())
	}
}
