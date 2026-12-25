package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/atomicfile"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/settings"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

func (a *app) agentsCmd() *cobra.Command {
	toggle := func(use, short string) *cobra.Command {
		cmd := &cobra.Command{
			Use:   use,
			Short: short,
			Long:  "Reversible preference toggle (no preview / `--yes` needed). `-a all`, `source sync -a all`, repair, rename, and delete-from-all skip unmanaged agents.",
			Args:  cobra.ExactArgs(1),
			RunE:  a.run(func(c *Context, args []string) error { return setManaged(c, args[0], strings.HasPrefix(use, "enable")) }),
		}
		return argHelp(cmd, "<AGENTS>", "Agent id, alias, comma-separated list, or 'all'")
	}
	return a.group(&cobra.Command{Use: "agents", Short: "Show or change which agents aghub manages (the selection `-a all` and other fan-outs read)"},
		&cobra.Command{Use: "list", Short: "List all known agents and whether aghub manages them", Args: cobra.NoArgs, RunE: a.run(agentsList)},
		toggle("enable <AGENTS>", "Turn one or more agents on (managed=true)"),
		toggle("disable <AGENTS>", "Turn one or more agents off (managed=false)"),
	)
}

// setManaged turns the named agents on or off, keeping every other choice.
func setManaged(c *Context, spec string, managed bool) error {
	selection, err := model.ParseAgentSelection(spec)
	if err != nil {
		return fmt.Errorf("invalid agents: %w", err)
	}
	named := selection.List
	if selection.All {
		named = model.AllAgents
	}
	// Unlike Rust, one writer at a time: of processes run together, each would
	// otherwise drop the others' changes after all of them reported success.
	// Only a busy lock refuses: where no lock file can be made, write as Rust does.
	warnf := lock.Warnf
	lock.Warnf = func(string, ...any) {}
	held, err := lock.Acquire("set managed agents", lock.Global)
	lock.Warnf = warnf
	var failed *lock.Error
	switch {
	case err == nil:
		defer held.Release()
	case errors.As(err, &failed) && failed.Kind == lock.KindWouldBlock:
		return &model.Error{Code: model.CodeMutationLockBusy, Message: failed.Msg}
	}
	disabled, _, err := settings.ReadDisabled()
	if err != nil {
		return err
	}
	on := []string{}
	for _, d := range agents.All {
		if slices.Contains(named, d.ID) && managed || !slices.Contains(named, d.ID) && !slices.Contains(disabled, d.ID) {
			on = append(on, string(d.ID))
		}
	}
	slices.Sort(on) // the file's order
	if err := writeEnabled(on); err != nil {
		return errors.New(model.IOMessage(err))
	}
	return agentsList(c, nil)
}

// writeEnabled stores the allow-list. A temp file and a rename: a half-written
// file would read as "manage everything". Unlike Rust, a symlinked agents.json
// stays a link and keeps its mode.
func writeEnabled(on []string) error {
	dir := paths.AppDataDir()
	if err := lock.MkdirAll(dir); err != nil {
		return err
	}
	text, err := output.Marshal(struct {
		Enabled []string `json:"enabled"`
	}{on})
	if err != nil {
		return err
	}
	path := paths.Join(dir, "agents.json")
	// Rust's own temp name and failures, which atomicfile would not reproduce;
	// also for a link, though its target is written another way.
	// On Windows a temporary file of its own, unlike Rust: two processes sharing
	// one can rename each other's and lose agents.json, which manages every
	// agent again. A folder of Rust's name still fails the write, as there.
	tmp := path + ".tmp"
	if info, err := os.Stat(tmp); runtime.GOOS == "windows" && (err != nil || !info.IsDir()) {
		tmp = path + "." + strconv.Itoa(os.Getpid()) + ".tmp"
		defer os.Remove(tmp) // gone already after the rename
	}
	if err := os.WriteFile(tmp, text, 0o666); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		if atomicfile.WriteTarget(path, text, 0o666) == nil {
			os.Remove(tmp)
			return nil
		}
		// The link leads where nothing can be written: replace it, as Rust does.
	}
	info, statErr := os.Stat(path)
	if statErr == nil {
		if err := os.Chmod(tmp, info.Mode().Perm()); err != nil {
			return err
		}
	}
	err = os.Rename(tmp, path)
	if err != nil && statErr == nil {
		// Windows refuses to rename over a read-only file. A read-only leftover
		// would then fail every later write, which Rust's does not.
		os.Chmod(tmp, info.Mode().Perm()|0o200)
	}
	return err
}

func agentsList(c *Context, _ []string) error {
	disabled, configured, err := settings.ReadDisabled()
	if err != nil {
		return err
	}
	type row struct {
		ID          model.AgentType `json:"id"`
		DisplayName string          `json:"display_name"`
		Managed     bool            `json:"managed"`
	}
	var rows []row
	for _, d := range agents.All {
		rows = append(rows, row{d.ID, d.DisplayName, !slices.Contains(disabled, d.ID)})
	}
	if c.JSON {
		return output.JSON(c.Stdout, struct {
			Configured bool  `json:"configured"`
			Agents     []row `json:"agents"`
		}{configured, rows})
	}
	table := [][]string{{"ID", "NAME", "MANAGED"}}
	for _, r := range rows {
		managed := "no"
		if r.Managed {
			managed = "yes"
		}
		table = append(table, []string{string(r.ID), r.DisplayName, managed})
	}
	_, err = fmt.Fprintln(c.Stdout, output.Table(table))
	return err
}
