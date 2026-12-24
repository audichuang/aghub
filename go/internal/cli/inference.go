package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

func (a *app) inferenceCmd() *cobra.Command {
	leaf := func(use, short string, args int) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(args), RunE: a.run(stub)}
	}
	byID := func(use, short string) *cobra.Command {
		return argHelp(leaf(use, short, 1), "<ID>", "Provider id from `inference list` (the ID column)")
	}
	providerFlags := func(cmd *cobra.Command, usage map[string]string) *cobra.Command {
		f := cmd.Flags()
		f.String("latin-name", "", usage["latin-name"])
		f.String("display-name", "", usage["display-name"])
		var format string
		f.Var(checked{one: &format, check: inferenceFormat}, "format", usage["format"])
		f.String("api-base-url", "", usage["api-base-url"])
		f.String("preset", "", usage["preset"])
		f.String("api-key", "", usage["api-key"])
		f.StringArray("model", nil, usage["model"])
		valued(cmd, "latin-name", "<NAME>")
		valued(cmd, "display-name", "<TEXT>")
		valued(cmd, "format", "<anthropic|openai_completions|openai_responses>")
		valued(cmd, "api-base-url", "<URL>")
		valued(cmd, "preset", "<NAME>")
		return cmd
	}
	add := providerFlags(leaf("add", "Add a provider. The API key is resolved from `--api-key <KEY>`, else `--api-key -` (reads stdin), else `$AGHUB_INFERENCE_API_KEY` — never echoed back. stdin is NOT read without the explicit `-`", 0), map[string]string{
		"latin-name":   "Machine-readable identifier, e.g. `my-openrouter`. ASCII; this is what agent configs reference",
		"display-name": "Human-readable label shown in the desktop UI",
		"format":       "Wire protocol the endpoint speaks",
		"api-base-url": "Endpoint root, e.g. `https://openrouter.ai/api/v1`",
		"preset":       "Optional named preset to seed defaults from (see the desktop provider presets); omit for a fully custom provider",
		"api-key":      "The API key. Pass `-` to read it from stdin, or set `$AGHUB_INFERENCE_API_KEY`, so it stays off argv.\n\nstdin is read ONLY for `-`. Reading it whenever stdin was not a tty hung forever on the open, idle pipe a non-interactive harness leaves behind.",
		"model":        "Model name (repeatable)",
	})
	update := providerFlags(byID("update <ID>", "Update a provider's metadata (and optionally its API key)"), map[string]string{
		"latin-name":   "New machine-readable identifier",
		"display-name": "New human-readable label",
		"format":       "New wire protocol",
		"api-base-url": "New endpoint root",
		"preset":       "New preset name; pass an empty string to clear it",
		"api-key":      "Replace the API key. Resolved from this flag only (stdin/env are not consulted on update — pass it explicitly)",
		"model":        "Replace the model list (repeatable). Omit to leave models unchanged",
	})
	require(add, "latin-name", "display-name", "format", "api-base-url")
	del := byID("delete <ID>", "Delete a provider and its API key. Destructive: needs `--yes`")
	del.Flags().BoolP("yes", "y", false, "Actually delete. Without it the command refuses")

	return a.group(&cobra.Command{Use: "inference", Short: "Manage the inference provider inventory (LLM endpoints + keys)"},
		leaf("list", "List all inference providers", 0),
		byID("get <ID>", "Show one provider by id"),
		add,
		update,
		del,
		byID("key <ID>", "Report whether an API key is stored for a provider (prints the masked preview only; NEVER the raw key)"),
	)
}

func inferenceFormat(s string) error {
	format := strings.ToLower(strings.TrimSpace(s))
	if oneOf("anthropic",
		"openai_completions", "openai_completion", "openai-chat-completions", "openai_chat_completions",
		"openai_responses", "openai_response", "openai-responses",
	)(format) != nil {
		return fmt.Errorf("unsupported inference provider format: %s (expected one of: anthropic|openai_completions|openai_responses)", format)
	}
	return nil
}
