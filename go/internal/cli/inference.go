package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

func (a *app) inferenceCmd() *cobra.Command {
	leaf := func(use, short string, args int) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(args), RunE: a.run(stub)}
	}
	providerFlags := func(cmd *cobra.Command) *cobra.Command {
		f := cmd.Flags()
		f.String("latin-name", "", "Machine-readable identifier `NAME`")
		f.String("display-name", "", "Human-readable label")
		var format string
		f.Var(checked{one: &format, check: inferenceFormat}, "format", "anthropic|openai_completions|openai_responses")
		f.String("api-base-url", "", "Endpoint root `URL`")
		f.String("preset", "", "Named preset to seed defaults from")
		f.String("api-key", "", "The API key")
		f.StringArray("model", nil, "Model name (repeatable)")
		return cmd
	}
	add := providerFlags(leaf("add", "Add a provider", 0))
	require(add, "latin-name", "display-name", "format", "api-base-url")
	del := leaf("delete <ID>", "Delete a provider and its API key", 1)
	del.Flags().BoolP("yes", "y", false, "Actually delete")

	return a.group(&cobra.Command{Use: "inference", Short: "Manage the inference provider inventory (LLM endpoints + keys)"},
		leaf("list", "List all inference providers", 0),
		leaf("get <ID>", "Show one provider by id", 1),
		add,
		providerFlags(leaf("update <ID>", "Update a provider's metadata", 1)),
		del,
		leaf("key <ID>", "Report whether an API key is stored for a provider", 1),
	)
}

func inferenceFormat(s string) error {
	return oneOf("anthropic",
		"openai_completions", "openai_completion", "openai-chat-completions", "openai_chat_completions",
		"openai_responses", "openai_response", "openai-responses",
	)(strings.ToLower(strings.TrimSpace(s)))
}
