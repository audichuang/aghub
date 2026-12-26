package cli

// What the user has to say yes to before an update replaces their own edits, or
// content with warning signs is installed (Go only). internal/skills decides.

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/skills"
)

func overwriteEditsFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("overwrite-edits", false, "Also replace skills you edited since they were installed. Without it they are kept. No copy of your edits is made")
}

func acceptFindingsFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("accept-findings", false, "Install content although the check for known warning signs stops it or cannot run. That check is no proof of safety either way (see `audit`)")
}

// consent is m with what the flags of cmd say yes to.
func consent(m skills.Mutation, cmd *cobra.Command) skills.Mutation {
	m.OverwriteEdits, _ = cmd.Flags().GetBool("overwrite-edits")
	m.AcceptFindings, _ = cmd.Flags().GetBool("accept-findings")
	return m
}

func keptEdits(err error) bool {
	var resync *skills.ResyncError
	return errors.As(err, &resync) && resync.Code == skills.CodeLocallyEdited
}

// findingsOf are the signs that refused an item, nil when that is not why.
func findingsOf(err error) any {
	var refused *skills.FindingsError
	if !errors.As(err, &refused) || len(refused.Findings) == 0 {
		return nil
	}
	return refused.Findings
}

// editedNote is the line below a table of updates, "" when none of them would
// touch an edited skill.
func editedNote(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf("note: you edited %d of them since they were installed, and an update keeps those unless you pass --overwrite-edits: %s\n",
		len(names), strings.Join(names, ", "))
}
