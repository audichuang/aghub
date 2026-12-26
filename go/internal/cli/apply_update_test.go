package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/skills"
	"github.com/audichuang/aghub/go/internal/update"
)

// Ports crates/cli/src/commands/apply_update.rs locked_resync_error and the
// codes of crates/skill-update/src/mutation.rs.
func TestLockedResyncError(t *testing.T) {
	c := &Context{}
	for _, want := range []struct {
		err           error
		message, code string
	}{
		{update.ErrEntryNotFound, "skill 'keep' is not in global lock", "SKILL_LOCK_ENTRY_NOT_FOUND"},
		{update.ErrMissingSkillPath, "locked skill has no skillPath", "SKILL_PATH_NOT_FOUND"},
		{update.ErrInvalidSkillPath, "locked skillPath is not a valid skill folder", "SKILL_PATH_NOT_FOUND"},
		{update.ErrSkillNotFound, "locked skillPath was not found in source", "SKILL_PATH_NOT_FOUND"},
		{update.ErrNotInstalled, "skill 'keep' is locked but no installed copy was found", "SKILL_NOT_INSTALLED"},
		{&skills.ResyncError{Code: "SKILL_NOT_INSTALLED"}, "skill 'keep' is locked but no installed copy was found", "SKILL_NOT_INSTALLED"},
		{&update.FetchError{Auth: true}, "failed to fetch source repository: authentication failed", "SOURCE_FETCH_FAILED"},
		{errors.New("disk"), "disk", "IO_ERROR"},
	} {
		if message, code := lockedResyncError(c, "keep", want.err); message != want.message || code != want.code {
			t.Errorf("%v: %q %q", want.err, message, code)
		}
	}
	message, code := lockedResyncError(c, "keep", &skills.ResyncError{Code: skills.CodeRenamedInSource, NewName: "keep-v2"})
	if !strings.Contains(message, "'keep'") || !strings.Contains(message, "keep-v2") || code != skills.CodeRenamedInSource {
		t.Error(message, code)
	}
	if message, code := lockedResyncError(c, "keep", update.ErrAmbiguousHost); !strings.Contains(message, "without its host") || code != "SOURCE_FETCH_FAILED" {
		t.Error(message, code)
	}
}

// Ports the token tests of crates/cli/src/commands/source.rs.
func TestSourceTokenSelection(t *testing.T) {
	isolate(t)
	for _, c := range []struct{ password, github, source, want string }{
		{"pw", "gh", "https://github.com/o/r", "pw"},
		{"pw", "gh", "https://tfs.corp.invalid/o/r.git", "pw"},
		{"", "gh", "https://github.com/o/r", "gh"},
		{"", "gh", "https://github.com./o/r", "gh"},
		{" ", "\t", "https://github.com/o/r", ""},
		{"", "gh", "https://api.github.com/o/r", ""},
		{"", "gh", "https://gitlab.com/o/r", ""},
		{"", "gh", "https://evil-github.com/o/r", ""},
		{"", "gh", "https://github.com.evil.com/o/r", ""},
	} {
		t.Setenv("GIT_PASSWORD", c.password)
		t.Setenv("GITHUB_TOKEN", c.github)
		if got := sourceToken(c.source); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}
