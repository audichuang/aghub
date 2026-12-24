package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) skillUsageCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skill-usage",
		Short: "Show Claude skill usage counts, least-used first (read-only)",
		Long:  "Reads Claude Code's own `skillUsage` counter from `~/.claude.json`; installed skills never dispatched show 0 uses. Claude-only — no other agent keeps such a counter.",
		Args:  cobra.NoArgs,
		RunE:  a.run(stub),
	}
	return cmd
}
