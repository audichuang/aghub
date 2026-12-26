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

// keptEdits reports that err kept a skill for its edits, and why nobody can tell
// whether there are any.
func keptEdits(err error) (uncompared string, kept bool) {
	var resync *skills.ResyncError
	if !errors.As(err, &resync) || resync.Code != skills.CodeLocallyEdited {
		return "", false
	}
	return resync.Uncompared, true
}

// findingsOf are the signs that refused an item, nil when that is not why.
func findingsOf(err error) any {
	var refused *skills.FindingsError
	if !errors.As(err, &refused) || len(refused.Findings) == 0 {
		return nil
	}
	return refused.Findings
}

// keptLine says why name was kept: an edit, or why nobody can tell.
func keptLine(name, uncompared, overwrite string) string {
	if uncompared != "" {
		return fmt.Sprintf("%s — it could not be compared with what was installed (%s), so it may hold edits of yours; to replace it: %s\n", name, uncompared, overwrite)
	}
	return fmt.Sprintf("%s — you edited it since it was installed; to replace your edits: %s\n", name, overwrite)
}

// keptNotes are the lines below a table of updates, about those an update keeps.
type keptNotes struct{ edited, uncompared []string }

func (n *keptNotes) add(name string, edited bool, uncompared string) {
	switch {
	case uncompared != "":
		n.uncompared = append(n.uncompared, name+" ("+uncompared+")")
	case edited:
		n.edited = append(n.edited, name)
	}
}

func (n keptNotes) String() (out string) {
	if len(n.edited) > 0 {
		out = fmt.Sprintf("note: you edited %d of them since they were installed, and an update keeps those unless you pass --overwrite-edits: %s\n",
			len(n.edited), strings.Join(n.edited, ", "))
	}
	if len(n.uncompared) > 0 {
		out += fmt.Sprintf("note: %d of them could not be compared with what was installed, and an update keeps those unless you pass --overwrite-edits: %s\n",
			len(n.uncompared), strings.Join(n.uncompared, ", "))
	}
	return out
}
