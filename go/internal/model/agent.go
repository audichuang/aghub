// Package model holds the types shared by every part of the CLI.
package model

import (
	"fmt"
	"slices"
	"strings"
)

// AgentType is the wire id of a supported agent.
type AgentType string

const (
	Claude      AgentType = "claude"
	Codex       AgentType = "codex"
	Openclaw    AgentType = "openclaw"
	OpenCode    AgentType = "opencode"
	Gemini      AgentType = "gemini"
	Cline       AgentType = "cline"
	Copilot     AgentType = "copilot"
	Cursor      AgentType = "cursor"
	Antigravity AgentType = "antigravity"
	Kiro        AgentType = "kiro"
	Windsurf    AgentType = "windsurf"
	Trae        AgentType = "trae"
	Zed         AgentType = "zed"
	JetBrainsAI AgentType = "jetbrains-ai"
	RooCode     AgentType = "roocode"
	Kimi        AgentType = "kimi"
	Mistral     AgentType = "mistral"
	Pi          AgentType = "pi"
	AugmentCode AgentType = "augmentcode"
	KiloCode    AgentType = "kilocode"
	Amp         AgentType = "amp"
	Factory     AgentType = "factory"
	Warp        AgentType = "warp"
	Hermes      AgentType = "hermes"
	Grok        AgentType = "grok"
	Omp         AgentType = "omp"
	ZCode       AgentType = "zcode"
	Dsh         AgentType = "dsh"
)

// AllAgents is the roster order: listings, "all" expansion, batch rows and
// first-error all follow it.
var AllAgents = []AgentType{
	Claude, Codex, Openclaw, OpenCode, Gemini, Cline, Copilot, Cursor,
	Antigravity, Kiro, Windsurf, Trae, Zed, JetBrainsAI, RooCode, Kimi,
	Mistral, Pi, AugmentCode, KiloCode, Amp, Factory, Warp, Hermes, Grok,
	Omp, ZCode, Dsh,
}

var agentAliases = map[string]AgentType{
	"jetbrains": JetBrainsAI,
	"jb":        JetBrainsAI,
	"roo":       RooCode,
	"kimi-cli":  Kimi,
	"augment":   AugmentCode,
	"kilo":      KiloCode,
	"oh-my-pi":  Omp,
}

// ParseAgent accepts an id or alias, case-insensitively, without trimming.
func ParseAgent(s string) (AgentType, error) {
	lower := strings.ToLower(s)
	if a, ok := agentAliases[lower]; ok {
		return a, nil
	}
	if a := AgentType(lower); slices.Contains(AllAgents, a) {
		return a, nil
	}
	return "", fmt.Errorf("Unknown agent type: %s", s)
}

// ParseAgentList parses a comma-separated list, keeping first occurrences.
func ParseAgentList(s string) ([]AgentType, error) {
	var out []AgentType
	for token := range strings.SplitSeq(s, ",") {
		token = strings.TrimSpace(token)
		if token == "" {
			return nil, fmt.Errorf("empty agent name in '%s'", s)
		}
		agent, err := ParseAgent(token)
		if err != nil {
			valid := make([]string, len(AllAgents))
			for i, a := range AllAgents {
				valid[i] = string(a)
			}
			return nil, fmt.Errorf("unknown agent '%s' (valid: %s)", token, strings.Join(valid, ", "))
		}
		if !slices.Contains(out, agent) {
			out = append(out, agent)
		}
	}
	return out, nil
}

// AgentSelection is a parsed --agent value.
type AgentSelection struct {
	All  bool
	List []AgentType // nil when All
}

// ParseAgentSelection parses "all", one id, or a comma-separated list.
func ParseAgentSelection(s string) (AgentSelection, error) {
	if strings.EqualFold(strings.TrimSpace(s), "all") {
		return AgentSelection{All: true}, nil
	}
	for token := range strings.SplitSeq(s, ",") {
		if strings.EqualFold(strings.TrimSpace(token), "all") {
			return AgentSelection{}, fmt.Errorf("'all' cannot be combined with agent ids in '%s'; pass either 'all' or an explicit list", s)
		}
	}
	list, err := ParseAgentList(s)
	if err != nil {
		return AgentSelection{}, err
	}
	return AgentSelection{List: list}, nil
}
