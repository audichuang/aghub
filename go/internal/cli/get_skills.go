package cli

import (
	"slices"

	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skills"
)

func getSkills(c *Context) error {
	log := c.Log()
	views := []skills.View{}
	add := func(agent model.AgentType, list []model.Skill) {
		for _, s := range list {
			views = append(views, skills.NewView(s, agent))
		}
	}
	across := c.Agents.All || c.AgentList
	if across {
		if c.Agents.All {
			log.Debugf("Loading resources for all agents (scope: %s)", load.ScopeName(c.Scope.Kind()))
		}
		for _, a := range load.All(c.Scope.Kind(), c.Scope.ProjectRoot(), log) {
			if c.Agents.All || slices.Contains(c.Agents.List, a.Agent) {
				add(a.Agent, a.Skills)
			}
		}
		log.Debugf("Found %d skills across all agents", len(views))
	} else {
		_, r, err := loadAgent(c)
		if err != nil {
			return err
		}
		add("", r.Skills)
		log.Debugf("Found %d skills", len(views))
	}
	if c.JSON {
		return output.JSON(c.Stdout, views)
	}
	var rows [][]string
	for _, v := range views {
		enabled, description := "no", ""
		if v.Enabled {
			enabled = "yes"
		}
		if v.Description != nil {
			description = *v.Description
		}
		rows = append(rows, []string{v.Name, string(v.Agent), enabled, truncate(description, 60)})
	}
	c.hint(func() string { return skillsHint(c) })
	return printRows(c, "No skills.", []string{"NAME", "AGENT", "ENABLED", "DESCRIPTION"}, rows, across)
}
