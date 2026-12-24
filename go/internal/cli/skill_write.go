package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/plugins"
	"github.com/audichuang/aghub/go/internal/skills"
)

// withSkills runs h for "<cmd> skills" and leaves the other resources to cmd.
func (a *app) withSkills(cmd *cobra.Command, h func(*Context, *cobra.Command, []string) error) *cobra.Command {
	rest := cmd.RunE
	skill := a.run(func(c *Context, args []string) error { return h(c, cmd, args) })
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if resourceNames[args[0]] == resSkills {
			return skill(cmd, args)
		}
		return rest(cmd, args)
	}
	return cmd
}

// mutation loads the agent's config as every single-agent command does and
// returns what a skill write of it needs.
func mutation(c *Context) (skills.Mutation, []model.Skill, error) {
	if c.AgentList {
		return skills.Mutation{}, nil, fmt.Errorf("`aghub-cli %s` with an --agent list is not implemented in the Go build yet", c.Path)
	}
	_, loaded, err := loadAgent(c)
	if err != nil {
		return skills.Mutation{}, nil, err
	}
	scope, err := c.Scope.WriteScope()
	if err != nil {
		return skills.Mutation{}, nil, err
	}
	log := c.Log()
	probe := func(agent model.AgentType) {
		if c.Verbose {
			logAvailability(c, agents.Get(agent))
		}
	}
	return skills.Mutation{Scope: scope, Log: log, Probe: probe, Load: func(agent model.AgentType) ([]model.Skill, error) {
		r, err := load.Load(agents.Get(agent), scope.ProjectRoot, c.Scope.Kind(), log)
		return r.Skills, err
	}}, loaded.Skills, nil
}

// flagValue is a string flag as clap's Option: nil unless given.
func flagValue(cmd *cobra.Command, name string) *string {
	if !cmd.Flags().Changed(name) {
		return nil
	}
	value := cmd.Flags().Lookup(name).Value.String()
	return &value
}

// toolList is --tools, each occurrence split on commas.
func toolList(cmd *cobra.Command) []string {
	// GetStringArray reads a lone empty value back as no value.
	out := []string{}
	for _, value := range cmd.Flags().Lookup("tools").Value.(pflag.SliceValue).GetSlice() {
		out = append(out, strings.Split(value, ",")...)
	}
	return out
}

func addSkill(c *Context, cmd *cobra.Command, _ []string) error {
	m, _, err := mutation(c)
	if err != nil {
		return err
	}
	if universal, _ := cmd.Flags().GetBool("universal"); universal {
		fmt.Fprintln(c.Stderr, "warning: --universal is deprecated and ignored; skill installs are always symlink-only (.aghub master + per-agent link)")
	}
	if cmd.Flags().Changed("instruction") {
		return fmt.Errorf("--instruction is only valid for sub-agents")
	}
	agent, name, log := c.Agents.List[0], flagValue(cmd, "name"), m.Log

	var added skills.Installed
	from := flagValue(cmd, "from")
	if from != nil {
		log.Debugf("Importing skill from: %s", strings.ToValidUTF8(*from, "\uFFFD"))
		if added, err = m.InstallLocal(*from, []model.AgentType{agent}, name); err != nil {
			return err
		}
		if added.AlreadyInstalled {
			fmt.Fprintf(c.Stderr, "note: nothing was written — the existing master was left as-is. To take the source's current content, "+
				"delete the skill (aghub-cli delete skills %s --yes) and remove the master it reports as kept, then add it again.\n", added.Skill.Name)
		}
		log.Debugf("Skill '%s' added successfully", added.Skill.Name)
	} else {
		if name == nil {
			return fmt.Errorf("--name is required when not using --from")
		}
		log.Debugf("Adding skill: %s", *name)
		added, err = m.Add(agent, model.Skill{Name: *name, Enabled: true, Description: flagValue(cmd, "description"),
			Author: flagValue(cmd, "author"), Version: flagValue(cmd, "version"), Tools: toolList(cmd)})
		if err != nil {
			return err
		}
		log.Debugf("Skill added successfully")
	}

	// A shared Referrer directory grants every agent that reads it.
	shared := skills.SharedWith(agent, m.Scope)
	if len(shared) > 0 {
		names := make([]string, len(shared))
		for i, other := range shared {
			names[i] = string(other)
		}
		fmt.Fprintf(c.Stderr, "note: agent '%s' writes this skill into a directory other agents read too (including %s); "+
			"they get it as well, and it cannot be removed from just one of them — name them together in one -a list, "+
			"or use --all-agents\n", agent, strings.Join(names, ", "))
	}
	if from == nil && added.AlreadyInstalled {
		fmt.Fprintf(c.Stderr, "note: nothing was written — skill '%s' is already installed for this agent; "+
			"use `aghub-cli update skills %s` to change its metadata\n", added.Skill.Name, added.Skill.Name)
	}

	view := skills.NewView(added.Skill, "")
	view.SharedWith, view.AlreadyInstalled = shared, added.AlreadyInstalled
	if c.JSON {
		return output.JSON(c.Stdout, view)
	}
	if view.AlreadyInstalled {
		_, err = fmt.Fprintf(c.Stdout, "skill '%s' is already installed\n", view.Name)
	} else {
		_, err = fmt.Fprintf(c.Stdout, "added skill '%s'\n", view.Name)
	}
	return err
}

func updateSkill(c *Context, cmd *cobra.Command, args []string) error {
	m, loaded, err := mutation(c)
	if err != nil {
		return err
	}
	if cmd.Flags().Changed("instruction") {
		return fmt.Errorf("--instruction is only valid for sub-agents")
	}
	name, log := args[1], m.Log
	log.Debugf("Updating skill: %s", name)
	var current *model.Skill
	for i := range loaded {
		if loaded[i].Name == name {
			current = &loaded[i]
			break
		}
	}
	if current == nil {
		return model.ResourceNotFound("skill", name)
	}
	patch := skills.Patch{Description: flagValue(cmd, "description"), Author: flagValue(cmd, "author"), Version: flagValue(cmd, "version")}
	if cmd.Flags().Changed("tools") {
		tools := toolList(cmd)
		patch.Tools = &tools
	}
	updated, err := m.Update(c.Agents.List[0], *current, patch, func() []skills.PluginRoot {
		var roots []skills.PluginRoot
		for _, r := range plugins.OwnedRoots(log) {
			roots = append(roots, skills.PluginRoot(r))
		}
		return roots
	})
	if err != nil {
		return err
	}
	log.Debugf("Skill updated successfully")
	if c.JSON {
		return output.JSON(c.Stdout, skills.NewView(updated, ""))
	}
	_, err = fmt.Fprintf(c.Stdout, "updated skill '%s'\n", updated.Name)
	return err
}
