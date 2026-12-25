package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
)

func (a *app) describeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "describe <RESOURCE> <NAME>",
		Short: "Show detailed info about a resource",
		Args:  resourceArgs(1, anyResource),
		RunE:  a.run(describe),
	}
	argHelp(cmd, "<RESOURCE>", "", "skills", "mcps", "sub-agents")
	return cmd
}

// field is one "key  value" line of the text form; a nil value is left out.
type field struct {
	key   string
	value any
}

func describe(c *Context, args []string) error {
	kind, name := resourceNames[args[0]], args[1]
	if kind == resSkills {
		return describeSkill(c, name)
	}
	d, r, err := loadAgent(c)
	if err != nil {
		return err
	}
	log := c.Log()
	if kind == resMcps {
		log.Debugf("Describing mcp: %s", name)
		i := slices.IndexFunc(r.Mcps, func(m model.McpServer) bool { return m.Name == name })
		if i < 0 {
			return model.ResourceNotFound("MCP server", name)
		}
		m := r.Mcps[i]
		log.Debugf("Found MCP server: %s", m.Name)
		var timeout any
		if m.Timeout != nil {
			timeout = *m.Timeout
		}
		return printValue(c, m, []field{{"name", m.Name}, {"enabled", m.Enabled}, {"transport", m.Transport}, {"timeout", timeout}})
	}
	log.Debugf("Describing sub-agent: %s", name)
	if err := ensureSubAgents(d); err != nil {
		return err
	}
	i := slices.IndexFunc(r.SubAgents, func(s model.SubAgent) bool { return s.Name == name })
	if i < 0 {
		return model.ResourceNotFound("sub_agent", name)
	}
	v := newSubAgentView(r.SubAgents[i], "")
	log.Debugf("Found sub-agent: %s", v.Name)
	text := func(s *string) any {
		if s == nil {
			return nil
		}
		return *s
	}
	sourcePath := text(v.SourcePath)
	if v.SourcePath != nil {
		sourcePath = paths.Native(*v.SourcePath)
	}
	return printValue(c, v, []field{{"name", v.Name}, {"description", text(v.Description)},
		{"instruction", text(v.Instruction)}, {"source_path", sourcePath}})
}

// printValue prints whole under --json, else one aligned line per field with
// strings bare and everything else as compact JSON.
func printValue(c *Context, whole any, fields []field) error {
	if c.JSON {
		return output.JSON(c.Stdout, whole)
	}
	width := 0
	for _, f := range fields {
		if f.value != nil {
			width = max(width, len(f.key))
		}
	}
	for _, f := range fields {
		if f.value == nil {
			continue
		}
		text, ok := f.value.(string)
		if !ok {
			pretty, err := output.Marshal(f.value)
			if err != nil {
				return err
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, pretty); err != nil {
				return err
			}
			text = compact.String()
		}
		if _, err := fmt.Fprintf(c.Stdout, "%-*s  %s\n", width, f.key, text); err != nil {
			return err
		}
	}
	return nil
}
