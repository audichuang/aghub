package cli

import (
	"fmt"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skills"
)

func (a *app) skillUsageCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skill-usage",
		Short: "Show Claude skill usage counts, least-used first (read-only)",
		Long:  "Reads Claude Code's own `skillUsage` counter from `~/.claude.json`; installed skills never dispatched show 0 uses. Claude-only — no other agent keeps such a counter.",
		Args:  cobra.NoArgs,
		RunE:  a.run(skillUsage),
	}
	return cmd
}

func skillUsage(c *Context, _ []string) error {
	// A config that does not load lists nothing, as in Rust.
	r, err := load.Load(agents.Get(model.Claude), "", model.GlobalOnly, c.Log())
	if err != nil {
		r.Skills = nil
	}
	rows := skills.ClaudeUsage(r.Skills)
	if c.JSON {
		return output.JSON(c.Stdout, rows)
	}
	if len(rows) == 0 {
		_, err := fmt.Fprintln(c.Stdout, "No Claude skills found.")
		return err
	}
	table := [][]string{{"SKILL", "USES", "LAST USED"}}
	for _, r := range rows {
		table = append(table, []string{r.Name, strconv.FormatUint(r.Count, 10), lastUsed(r.LastUsed)})
	}
	_, err = fmt.Fprintln(c.Stdout, output.Table(table))
	return err
}

// lastUsed is the local "YYYY-MM-DD HH:MM" of epoch milliseconds, "never" for
// none or for a time chrono cannot hold.
func lastUsed(millis *int64) string {
	if millis == nil {
		return "never"
	}
	at := time.UnixMilli(*millis)
	if year := at.UTC().Year(); year < -262143 || year > 262142 {
		return "never"
	}
	at = at.Local()
	text := at.Format("2006-01-02 15:04")
	if at.Year() > 9999 {
		text = "+" + text // chrono signs a five-digit year
	}
	return text
}
