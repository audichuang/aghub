package logic

// lib/skill-context-cost.ts: what installed skills cost an agent at every turn.
// The prototype's internal/app/panel.go holds a copy that should go.

import (
	"math"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	maxDescriptionChars  = 1536
	defaultContextWindow = 200_000
)

func isCJK(r rune) bool {
	for _, block := range [][2]rune{{0x3000, 0x30FF}, {0x3400, 0x4DBF}, {0x4E00, 0x9FFF}, {0xF900, 0xFAFF}, {0xFF00, 0xFFEF}} {
		if r >= block[0] && r <= block[1] {
			return true
		}
	}
	return false
}

// EstimateTokens buckets CJK apart from everything else.
func EstimateTokens(text string) int {
	cjk := 0
	for _, r := range text {
		if isCJK(r) {
			cjk++
		}
	}
	return int(math.Ceil(float64(cjk)/1.03 + float64(utf8.RuneCountInString(text)-cjk)/4.75))
}

// ListingBudgetChars is 1% of the window at 4 bytes a token; 0 is the default
// window.
func ListingBudgetChars(window int) int {
	if window == 0 {
		window = defaultContextWindow
	}
	return max(1, window*4/100)
}

// CostInput is one skill of the listing.
type CostInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type ContextCost struct {
	SkillCount      int `json:"skillCount"`
	TotalChars      int `json:"totalChars"`
	TotalTokens     int `json:"totalTokens"`
	BudgetChars     int `json:"budgetChars"`
	OverBudgetChars int `json:"overBudgetChars"`
	// MinDemotedSkills is a lower bound on the descriptions the agent drops.
	MinDemotedSkills int `json:"minDemotedSkills"`
}

// EstimateSkillContextCost counts each name once.
func EstimateSkillContextCost(skills []CostInput, window int) ContextCost {
	seen := map[string]bool{}
	var lines []string
	var savings []int
	c := ContextCost{BudgetChars: ListingBudgetChars(window)}
	for _, s := range skills {
		if seen[s.Name] {
			continue
		}
		seen[s.Name] = true
		name := len(utf16.Encode([]rune(s.Name)))
		description := utf16.Encode([]rune(s.Description))
		description = description[:min(len(description), maxDescriptionChars)]
		entry := name + 4 + len(description)
		c.TotalChars += entry
		savings = append(savings, entry-(name+2))
		lines = append(lines, "- "+s.Name+": "+string(utf16.Decode(description)))
	}
	c.SkillCount = len(lines)
	c.TotalChars += max(0, len(lines)-1)
	c.TotalTokens = EstimateTokens(strings.Join(lines, "\n"))
	c.OverBudgetChars = max(0, c.TotalChars-c.BudgetChars)
	slices.SortFunc(savings, func(a, b int) int { return b - a })
	for freed := 0; freed < c.OverBudgetChars && c.MinDemotedSkills < len(savings); c.MinDemotedSkills++ {
		freed += savings[c.MinDemotedSkills]
	}
	return c
}
