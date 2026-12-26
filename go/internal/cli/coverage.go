package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
)

func (a *app) coverageCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "coverage",
		Short: "Show which agents share a skills directory and which need a per-agent link (read-only)",
		Long:  "A static per-agent CAPABILITY matrix — it does not name skills or count them, and its output is identical for an empty project and a full one. For per-skill link state use `doctor --verify-links`.",
		Args:  cobra.NoArgs,
		RunE:  a.run(coverage),
	}
}

// availability is whether the agent has left its directory here, and its program.
func availability(d *agents.Descriptor) (dir, cli bool) {
	if d.DataDir != nil {
		if path := d.DataDir(); path != "" {
			_, err := os.Stat(path)
			dir = err == nil
		}
	}
	// A relative PATH entry counts, as it does for the Rust `which` crate.
	_, err := exec.LookPath(d.CLIName)
	return dir, err == nil || errors.Is(err, exec.ErrDot)
}

func logAvailability(c *Context, d *agents.Descriptor) {
	dir, cli := availability(d)
	c.Log().Debugf("availability for agent '%s': has_global_directory=%t, has_cli=%t",
		d.ID, dir, cli)
}

// coverage is a static capability matrix: where each agent's skill link would
// go at this scope and who else reads that directory.
func coverage(c *Context, _ []string) error {
	type row struct {
		ID         model.AgentType   `json:"id"`
		Scope      string            `json:"scope"`
		NeedsLink  bool              `json:"needs_link"`
		Supported  bool              `json:"supported"`
		SharedWith []model.AgentType `json:"shared_with"`
	}
	var rows []row
	table := [][]string{{"AGENT", "SUPPORTED", "REFERRER DIR", "SHARES WITH"}}
	for _, d := range agents.All {
		if c.Verbose {
			logAvailability(c, d)
		}
		dir := d.SkillWritePath(c.Scope.ProjectRoot(), c.Scope.Kind())
		supported := dir != ""
		shared := []model.AgentType{}
		if supported {
			shared = agents.SharedWith(d.ID, dir, c.Scope.ProjectRoot(), c.Scope.Kind())
		}
		rows = append(rows, row{d.ID, c.Scope.Label(), supported, supported, shared})

		yes, shares := "yes", "-"
		if !supported {
			yes, dir = "no", "-"
		}
		if len(shared) > 0 {
			names := make([]string, len(shared))
			for i, id := range shared {
				names[i] = string(id)
			}
			shares = strings.Join(names, ", ")
		}
		table = append(table, []string{string(d.ID), yes, paths.Native(dir), shares})
	}
	if c.JSON {
		return output.JSON(c.Stdout, rows)
	}
	_, err := fmt.Fprintln(c.Stdout, output.Table(table))
	return err
}
