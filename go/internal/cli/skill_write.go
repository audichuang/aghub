package cli

import (
	"cmp"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/audichuang/aghub/go/internal/batch"
	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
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
func mutation(c *Context, agent model.AgentType) (skills.Mutation, []model.Skill, error) {
	scope, scopeErr := c.Scope.WriteScope()
	if scopeErr == nil {
		skills.Recover(scope)
	}
	_, loaded, err := loadAgentFor(c, agent)
	if err = cmp.Or(err, scopeErr); err != nil {
		return skills.Mutation{}, nil, err
	}
	return skillMutation(c, scope.ProjectRoot), loaded.Skills, nil
}

// listedSkills runs one for each agent of a --agent list.
func listedSkills(c *Context, verb string, one func(model.AgentType) (skills.View, error)) error {
	texts := map[string]string{}
	view, err := batch.RunSkill(c.Agents.List, c.Scope.Kind(), func(id model.AgentType) (any, error) {
		c.Log().Debugf("Running for agent: %s", id)
		row, err := one(id)
		if err != nil {
			return nil, errors.New(strings.Join(errorChain(err), ": "))
		}
		texts[string(id)] = verb + " skill '" + row.Name + "'\n"
		if row.AlreadyInstalled {
			texts[string(id)] = "skill '" + row.Name + "' is already installed\n"
		}
		return row, nil
	})
	if err != nil {
		return err
	}
	return emitAgentView(c, view, func(agent string) string { return texts[agent] })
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
	if c.AgentList {
		return listedSkills(c, "added", func(id model.AgentType) (skills.View, error) { return addSkillFor(c, cmd, id) })
	}
	view, err := addSkillFor(c, cmd, c.Agents.List[0])
	if err != nil {
		return err
	}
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

func addSkillFor(c *Context, cmd *cobra.Command, agent model.AgentType) (skills.View, error) {
	var none skills.View
	m, _, err := mutation(c, agent)
	if err != nil {
		return none, err
	}
	if universal, _ := cmd.Flags().GetBool("universal"); universal {
		fmt.Fprintln(c.Stderr, "warning: --universal is deprecated and ignored; skill installs are always symlink-only (.aghub master + per-agent link)")
	}
	if cmd.Flags().Changed("instruction") {
		return none, fmt.Errorf("--instruction is only valid for sub-agents")
	}
	name, log := flagValue(cmd, "name"), m.Log

	var added skills.Installed
	from := flagValue(cmd, "from")
	if from != nil {
		log.Debugf("Importing skill from: %s", paths.Native(strings.ToValidUTF8(*from, "\uFFFD")))
		if added, err = consent(m, cmd).InstallLocal(*from, []model.AgentType{agent}, name); err != nil {
			return none, err
		}
		if added.AlreadyInstalled {
			fmt.Fprintf(c.Stderr, "note: nothing was written — the existing master was left as-is. To take the source's current content, "+
				"delete the skill (aghub-cli delete skills %s --yes) and remove the master it reports as kept, then add it again.\n", added.Skill.Name)
		}
		log.Debugf("Skill '%s' added successfully", added.Skill.Name)
	} else {
		if name == nil {
			return none, fmt.Errorf("--name is required when not using --from")
		}
		log.Debugf("Adding skill: %s", *name)
		added, err = m.Add(agent, model.Skill{Name: *name, Enabled: true, Description: flagValue(cmd, "description"),
			Author: flagValue(cmd, "author"), Version: flagValue(cmd, "version"), Tools: toolList(cmd)})
		if err != nil {
			return none, err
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

	view := added.View()
	view.SharedWith = shared
	return view, nil
}

func updateSkill(c *Context, cmd *cobra.Command, args []string) error {
	if c.AgentList {
		return listedSkills(c, "updated", func(id model.AgentType) (skills.View, error) { return updateSkillFor(c, cmd, args, id) })
	}
	view, err := updateSkillFor(c, cmd, args, c.Agents.List[0])
	if err != nil {
		return err
	}
	if c.JSON {
		return output.JSON(c.Stdout, view)
	}
	_, err = fmt.Fprintf(c.Stdout, "updated skill '%s'\n", view.Name)
	return err
}

func updateSkillFor(c *Context, cmd *cobra.Command, args []string, agent model.AgentType) (skills.View, error) {
	var none skills.View
	m, loaded, err := mutation(c, agent)
	if err != nil {
		return none, err
	}
	if cmd.Flags().Changed("instruction") {
		return none, fmt.Errorf("--instruction is only valid for sub-agents")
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
		return none, model.ResourceNotFound("skill", name)
	}
	patch := skills.Patch{Description: flagValue(cmd, "description"), Author: flagValue(cmd, "author"), Version: flagValue(cmd, "version")}
	if cmd.Flags().Changed("tools") {
		tools := toolList(cmd)
		patch.Tools = &tools
	}
	updated, err := m.Update(agent, *current, patch, func() []skills.PluginRoot { return manage.PluginRoots(log) })
	if err != nil {
		return none, err
	}
	log.Debugf("Skill updated successfully")
	return skills.NewView(updated, ""), nil
}
