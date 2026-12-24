package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) skillUsageCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skill-usage",
		Short: "Show Claude skill usage counts, least-used first (read-only)",
		Args:  cobra.NoArgs,
		RunE:  a.run(stub),
	}
	return cmd
}
