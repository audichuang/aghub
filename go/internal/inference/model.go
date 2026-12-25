// Package inference is the provider inventory shared with the Rust build:
// metadata in a SQLite file both builds open, API keys in the OS keyring.
package inference

import (
	"fmt"
	"strings"
)

// Format is the wire protocol a provider speaks.
type Format string

const (
	Anthropic         Format = "anthropic"
	OpenAICompletions Format = "openai_completions"
	OpenAIResponses   Format = "openai_responses"
)

// ParseFormat accepts every spelling the Rust build does.
func ParseFormat(value string) (Format, error) {
	// ASCII lowercasing only: Unicode folding would accept "openaİ_responses".
	name := strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, strings.TrimSpace(value))
	switch name {
	case "anthropic":
		return Anthropic, nil
	case "openai_completion", "openai_completions", "openai-chat-completions", "openai_chat_completions":
		return OpenAICompletions, nil
	case "openai_response", "openai_responses", "openai-responses":
		return OpenAIResponses, nil
	}
	return "", fmt.Errorf("unsupported inference provider format: %s", name)
}

// Provider is the persisted metadata; field order is the JSON key order.
type Provider struct {
	ID           string   `json:"id"`
	LatinName    string   `json:"latin_name"`
	DisplayName  string   `json:"display_name"`
	Format       Format   `json:"format"`
	APIBaseURL   string   `json:"api_base_url"`
	Preset       *string  `json:"preset"`
	MaskedAPIKey string   `json:"masked_api_key"`
	Models       []string `json:"models"`
}

// Input is what Create takes.
type Input struct {
	LatinName   string
	DisplayName string
	Format      Format
	APIBaseURL  string
	Preset      string // blank means none
	APIKey      string // write-only
	Models      []string
}

// Patch is what Update takes; nil leaves a field alone, an empty Models clears
// the list.
type Patch struct {
	LatinName   *string
	DisplayName *string
	Format      *Format
	APIBaseURL  *string
	Preset      *string // blank clears it
	APIKey      *string // write-only
	Models      []string
}
