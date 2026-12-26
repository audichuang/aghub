package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/inference"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
)

// InferenceCredentials is where API keys go. Only tests replace it: like a Rust
// release build, the shipped binary reads no test environment variable.
var InferenceCredentials = func(warn io.Writer, verbose bool) inference.CredentialStore {
	return &inference.NativeCredentials{Warn: warn, Verbose: verbose}
}

const apiKeyEnv = "AGHUB_INFERENCE_API_KEY"

func inferenceStore(c *Context) inference.Store {
	return inference.Store{Dir: paths.AppDataDir(), Credentials: InferenceCredentials(c.Stderr, c.Verbose), Warn: c.Stderr, Verbose: c.Verbose}
}

func (a *app) inferenceCmd() *cobra.Command {
	leaf := func(use, short string, args cobra.PositionalArgs, h handler) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: args, RunE: a.run(h)}
	}
	// byID takes the provider id.
	byID := func(use, short string, h handler) *cobra.Command {
		return argHelp(leaf(use, short, cobra.ExactArgs(1), h), "<ID>", "Provider id from `inference list` (the ID column)")
	}

	var add, update providerFlags
	addCmd := leaf("add", "Add a provider. The API key is resolved from `--api-key <KEY>`, else `--api-key -` (reads stdin), else `$AGHUB_INFERENCE_API_KEY` — never echoed back. stdin is NOT read without the explicit `-`", cobra.NoArgs, add.add)
	add.register(addCmd, map[string]string{
		"latin-name":   "Machine-readable identifier, e.g. `my-openrouter`. ASCII; this is what agent configs reference",
		"display-name": "Human-readable label shown in the desktop UI",
		"format":       "Wire protocol the endpoint speaks",
		"api-base-url": "Endpoint root, e.g. `https://openrouter.ai/api/v1`",
		"preset":       "Optional named preset to seed defaults from (see the desktop provider presets); omit for a fully custom provider",
		"api-key":      "The API key. Pass `-` to read it from stdin, or set `$AGHUB_INFERENCE_API_KEY`, so it stays off argv.\n\nstdin is read ONLY for `-`. Reading it whenever stdin was not a tty hung forever on the open, idle pipe a non-interactive harness leaves behind.",
		"model":        "Model name (repeatable)",
	})
	require(addCmd, "latin-name", "display-name", "format", "api-base-url")

	updateCmd := byID("update <ID>", "Update a provider's metadata (and optionally its API key)", update.update)
	update.register(updateCmd, map[string]string{
		"latin-name":   "New machine-readable identifier",
		"display-name": "New human-readable label",
		"format":       "New wire protocol",
		"api-base-url": "New endpoint root",
		"preset":       "New preset name; pass an empty string to clear it",
		"api-key":      "Replace the API key. Resolved from this flag only (stdin/env are not consulted on update — pass it explicitly)",
		"model":        "Replace the model list (repeatable). Omit to leave models unchanged",
	})

	var yes bool
	del := byID("delete <ID>", "Delete a provider and its API key. Destructive: needs `--yes`", deleteProvider(&yes))
	del.Flags().BoolVarP(&yes, "yes", "y", false, "Actually delete. Without it the command refuses")

	return a.group(&cobra.Command{Use: "inference", Short: "Manage the inference provider inventory (LLM endpoints + keys)"},
		leaf("list", "List all inference providers", cobra.NoArgs, inferenceList),
		byID("get <ID>", "Show one provider by id", inferenceGet),
		addCmd,
		updateCmd,
		del,
		byID("key <ID>", "Report whether an API key is stored for a provider (prints the masked preview only; NEVER the raw key)", inferenceKey),
	)
}

// providerFlags are the values of add and update.
type providerFlags struct {
	cmd                                                  *cobra.Command
	latinName, displayName, format, baseURL, preset, key string
	models                                               []string
}

func (p *providerFlags) register(cmd *cobra.Command, usage map[string]string) {
	p.cmd = cmd
	f := cmd.Flags()
	f.StringVar(&p.latinName, "latin-name", "", usage["latin-name"])
	f.StringVar(&p.displayName, "display-name", "", usage["display-name"])
	f.Var(checked{one: &p.format, check: inferenceFormat}, "format", usage["format"])
	f.StringVar(&p.baseURL, "api-base-url", "", usage["api-base-url"])
	f.StringVar(&p.preset, "preset", "", usage["preset"])
	f.StringVar(&p.key, "api-key", "", usage["api-key"])
	f.StringArrayVar(&p.models, "model", nil, usage["model"])
	valued(cmd, "latin-name", "<NAME>")
	valued(cmd, "display-name", "<TEXT>")
	valued(cmd, "format", "<anthropic|openai_completions|openai_responses>")
	valued(cmd, "api-base-url", "<URL>")
	valued(cmd, "preset", "<NAME>")
	valued(cmd, "api-key", "<API_KEY>")
	valued(cmd, "model", "<MODEL>")
}

// given is the flag's value, or nil when it was not on the command line.
func (p *providerFlags) given(name string, value *string) *string {
	if p.cmd.Flags().Changed(name) {
		return value
	}
	return nil
}

func inferenceFormat(s string) error {
	if _, err := inference.ParseFormat(s); err != nil {
		return fmt.Errorf("%w (expected one of: anthropic|openai_completions|openai_responses)", err)
	}
	return nil
}

func inferenceList(c *Context, _ []string) error {
	providers, err := inferenceStore(c).List()
	if err != nil {
		return err
	}
	if c.JSON {
		return output.JSON(c.Stdout, providers)
	}
	if len(providers) == 0 {
		fmt.Fprintln(c.Stdout, "No inference providers.")
		return nil
	}
	rows := [][]string{{"ID", "LATIN", "DISPLAY", "FORMAT", "BASE URL"}}
	for _, p := range providers {
		rows = append(rows, []string{p.ID, p.LatinName, p.DisplayName, string(p.Format), p.APIBaseURL})
	}
	fmt.Fprintln(c.Stdout, output.Table(rows))
	return nil
}

// printProvider cannot leak the key: Provider only carries the masked preview.
func printProvider(c *Context, p inference.Provider) error {
	if c.JSON {
		return output.JSON(c.Stdout, p)
	}
	w := c.Stdout
	fmt.Fprintf(w, "id:           %s\n", p.ID)
	fmt.Fprintf(w, "latin_name:   %s\n", p.LatinName)
	fmt.Fprintf(w, "display_name: %s\n", p.DisplayName)
	fmt.Fprintf(w, "format:       %s\n", p.Format)
	fmt.Fprintf(w, "api_base_url: %s\n", p.APIBaseURL)
	if p.Preset != nil {
		fmt.Fprintf(w, "preset:       %s\n", *p.Preset)
	}
	fmt.Fprintf(w, "masked_key:   %s\n", p.MaskedAPIKey)
	if len(p.Models) > 0 {
		fmt.Fprintf(w, "models:       %s\n", strings.Join(p.Models, ", "))
	}
	return nil
}

func inferenceGet(c *Context, args []string) error {
	p, err := inferenceStore(c).Get(args[0])
	if err != nil {
		return err
	}
	return printProvider(c, p)
}

// apiKey resolves add's key. stdin is read only for "-": an idle pipe would
// otherwise block forever.
func apiKey(flag *string) (string, error) {
	if flag != nil && *flag != "-" {
		return *flag, nil
	}
	if flag != nil {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", errors.New(model.IOMessage(err))
		}
		if !utf8.Valid(data) {
			return "", errors.New("stream did not contain valid UTF-8")
		}
		if key := strings.TrimSpace(string(data)); key != "" {
			return key, nil
		}
		return "", errors.New("--api-key - was given but stdin was empty; pipe the key in, or pass it as --api-key <KEY>, or set $" + apiKeyEnv)
	}
	if env := os.Getenv(apiKeyEnv); utf8.ValidString(env) {
		if key := strings.TrimSpace(env); key != "" {
			return key, nil
		}
	}
	return "", errors.New("missing api key: pass --api-key <KEY>, pass `--api-key -` to read it from stdin, or set $" + apiKeyEnv)
}

func (p *providerFlags) add(c *Context, _ []string) error {
	key, err := apiKey(p.given("api-key", &p.key))
	if err != nil {
		return err
	}
	format, err := inference.ParseFormat(p.format)
	if err != nil {
		return err
	}
	provider, err := inferenceStore(c).Create(inference.Input{
		LatinName: p.latinName, DisplayName: p.displayName, Format: format,
		APIBaseURL: p.baseURL, Preset: p.preset, APIKey: key, Models: p.models,
	})
	if err != nil {
		return err
	}
	return printProvider(c, provider)
}

func (p *providerFlags) update(c *Context, args []string) error {
	patch := inference.Patch{
		LatinName:   p.given("latin-name", &p.latinName),
		DisplayName: p.given("display-name", &p.displayName),
		APIBaseURL:  p.given("api-base-url", &p.baseURL),
		Preset:      p.given("preset", &p.preset),
		APIKey:      p.given("api-key", &p.key), // as given, "-" included
		Models:      p.models,
	}
	if p.cmd.Flags().Changed("format") {
		format, err := inference.ParseFormat(p.format)
		if err != nil {
			return err
		}
		patch.Format = &format
	}
	provider, err := inferenceStore(c).Update(args[0], patch)
	if err != nil {
		return err
	}
	return printProvider(c, provider)
}

func deleteProvider(yes *bool) handler {
	return func(c *Context, args []string) error {
		if !*yes {
			// An unknown id gets the answer --yes gives it, not the refusal.
			quiet := inferenceStore(c)
			quiet.Verbose, quiet.Warn = false, nil
			if err := quiet.Missing(args[0]); err != nil {
				return err
			}
			return fmt.Errorf("refusing to delete inference provider '%s' without --yes (this also removes its stored API key)", args[0])
		}
		store := inferenceStore(c)
		p, err := store.Get(args[0])
		if err != nil {
			return err
		}
		if _, err := inference.DeleteProviderCascade(store, p); err != nil {
			return err
		}
		return printProvider(c, p)
	}
}

func inferenceKey(c *Context, args []string) error {
	store := inferenceStore(c)
	_, stored, err := store.APIKey(args[0])
	if err != nil {
		return err
	}
	p, err := store.Get(args[0])
	if err != nil {
		return err
	}
	// Never the raw key: only the masked preview and whether one is stored.
	if c.JSON {
		return output.JSON(c.Stdout, struct {
			ID           string `json:"id"`
			MaskedAPIKey string `json:"maskedApiKey"`
			Stored       bool   `json:"stored"`
		}{p.ID, p.MaskedAPIKey, stored})
	}
	fmt.Fprintf(c.Stdout, "%s\t%s\tstored=%t\n", p.ID, p.MaskedAPIKey, stored)
	return nil
}
