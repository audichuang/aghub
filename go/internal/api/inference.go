package api

import (
	"bytes"
	"cmp"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/audichuang/aghub/go/internal/inference"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
)

func init() {
	handle("GET /inference/providers", listProviders)
	handle("POST /inference/providers", createProvider)
	handle("PUT /inference/providers/{latin_name}", updateProvider)
	handle("DELETE /inference/providers/{latin_name}", deleteProvider)
	handle("GET /inference/providers/{latin_name}/password", providerPassword)
	handle("GET /inference/presets", listPresets)

	handle("GET /inference/agents/opencode/providers", listOpenCode)
	handle("POST /inference/agents/opencode/providers", createOpenCode)
	handle("PUT /inference/agents/opencode/providers/{id}", updateOpenCode)
	handle("DELETE /inference/agents/opencode/providers/{id}", deleteOpenCode)
	handle("POST /inference/agents/opencode/providers/{id}/sync", syncOpenCode)

	handle("GET /inference/agents/codex/providers", listCodex)
	handle("POST /inference/agents/codex/providers", createCodex)
	handle("PUT /inference/agents/codex/providers/{id}", updateCodex)
	handle("DELETE /inference/agents/codex/providers/{id}", deleteCodex)
	handle("POST /inference/agents/codex/providers/{id}/sync", syncCodex)
	handle("GET /inference/agents/codex/state", codexState)
	handle("DELETE /inference/agents/codex/state", clearCodex)
	handle("PUT /inference/agents/codex/profile", updateCodexProfile)
	handle("PUT /inference/agents/codex/profiles/{profile_id}/provider", updateCodexProfileProvider)

	handle("GET /inference/agents/claude/state", claudeState)
	handle("DELETE /inference/agents/claude/state", clearClaude)
	handle("POST /inference/agents/claude/providers", createClaude)
	handle("PUT /inference/agents/claude/providers/{id}", updateClaude)
	handle("DELETE /inference/agents/claude/providers/{id}", deleteClaude)
	handle("POST /inference/agents/claude/providers/{id}/sync", syncClaude)
}

// inventory is the provider store of this server.
func (r *request) inventory() inference.Store {
	cfg := r.server.cfg
	return inference.Store{Dir: cfg.AppDataDir, Warn: cfg.Log,
		Credentials: &inference.NativeCredentials{Warn: cfg.Log, Keyring: cfg.Keyring}}
}

// inferenceFailure is the answer to a failure of the inference package. A file
// that does not parse is named by its agent, never by its path.
func (r *request) inferenceFailure(err error) error {
	var file *inference.FileError
	if errors.As(err, &file) {
		return fail(http.StatusBadRequest, "INVALID_PARAM", "invalid "+file.Agent+" "+file.What+": "+file.Message)
	}
	switch inference.KindOf(err) {
	case inference.KindInvalid:
		return fail(http.StatusBadRequest, "INVALID_PARAM", err.Error())
	case inference.KindExists:
		return fail(http.StatusConflict, model.CodeResourceExists, err.Error())
	case inference.KindNotFound:
		return fail(http.StatusNotFound, model.CodeResourceNotFound, err.Error())
	case inference.KindKeyring:
		return fail(http.StatusInternalServerError, "KEYCHAIN_ERROR", err.Error())
	case inference.KindUnavailable:
		r.server.log.Warnf("%s", err)
		return fail(http.StatusServiceUnavailable, model.CodeKeychainUnavailable,
			"Credential storage is temporarily unavailable. Please try again.")
	}
	return fail(http.StatusInternalServerError, "INFERENCE_PROVIDER_STORE_ERROR", err.Error())
}

// ── inventory ───────────────────────────────────────────────────────────────

func listProviders(r *request) (any, error) {
	providers, err := r.inventory().List()
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	return providers, nil
}

var providerFormat = &jsonc.Type{Kind: jsonc.Enum, Variants: []string{"anthropic", "openai_completions", "openai_responses"}}

var (
	createProviderType = object("CreateInferenceProviderRequest",
		field("latin_name", jsonString), field("display_name", jsonString), field("format", providerFormat),
		field("api_base_url", jsonString), field("preset", optString), field("api_key", jsonString),
		field("models", optStrings))
	updateProviderType = object("UpdateInferenceProviderRequest",
		field("latin_name", optString), field("display_name", optString),
		field("format", &jsonc.Type{Kind: jsonc.Enum, Optional: true, Variants: providerFormat.Variants}),
		field("api_base_url", optString), field("preset", optString), field("api_key", optString),
		field("models", optStrings))
)

// models is the body's model list, nil when it was left out or null.
func models(body *jsonc.Object) []string {
	if v, _ := body.Get("models"); v == nil {
		return nil
	}
	return strList(body, "models")
}

func createProvider(r *request) (any, error) {
	body, err := r.decode(createProviderType)
	if err != nil {
		return nil, err
	}
	p, err := r.inventory().Create(inference.Input{
		LatinName: str(body, "latin_name"), DisplayName: str(body, "display_name"),
		Format: inference.Format(str(body, "format")), APIBaseURL: str(body, "api_base_url"),
		Preset: str(body, "preset"), APIKey: str(body, "api_key"), Models: models(body),
	})
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	return created{p}, nil
}

// byLatinName finds the provider a route names.
func (r *request) byLatinName(store inference.Store) (inference.Provider, error) {
	providers, err := store.List()
	if err != nil {
		return inference.Provider{}, r.inferenceFailure(err)
	}
	name := r.params["latin_name"]
	i := slices.IndexFunc(providers, func(p inference.Provider) bool { return p.LatinName == name })
	if i < 0 {
		return inference.Provider{}, fail(http.StatusNotFound, model.CodeResourceNotFound,
			"inference provider '"+name+"' not found")
	}
	return providers[i], nil
}

func updateProvider(r *request) (any, error) {
	body, err := r.decode(updateProviderType)
	if err != nil {
		return nil, err
	}
	store := r.inventory()
	p, err := r.byLatinName(store)
	if err != nil {
		return nil, err
	}
	patch := inference.Patch{
		LatinName: strPtr(body, "latin_name"), DisplayName: strPtr(body, "display_name"),
		APIBaseURL: strPtr(body, "api_base_url"), Preset: strPtr(body, "preset"),
		APIKey: strPtr(body, "api_key"), Models: models(body),
	}
	if format := strPtr(body, "format"); format != nil {
		patch.Format = (*inference.Format)(format)
	}
	updated, err := store.Update(p.ID, patch)
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	return updated, nil
}

func deleteProvider(r *request) (any, error) {
	store := r.inventory()
	p, err := r.byLatinName(store)
	if err != nil {
		return nil, err
	}
	// Detaches every agent first, so none keeps pointing at a removed provider.
	if _, err := inference.DeleteProviderCascade(store, p); err != nil {
		return nil, r.inferenceFailure(err)
	}
	return noContent{}, nil
}

// providerPassword is the one answer that carries a key in full.
func providerPassword(r *request) (any, error) {
	store := r.inventory()
	p, err := r.byLatinName(store)
	if err != nil {
		return nil, err
	}
	key, found, err := store.APIKey(p.ID)
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	if !found {
		return nil, fail(http.StatusNotFound, model.CodeResourceNotFound, noKey(p))
	}
	return struct {
		LatinName string `json:"latin_name"`
		APIKey    string `json:"api_key"`
	}{p.LatinName, key}, nil
}

func noKey(p inference.Provider) string {
	return "inference provider '" + p.DisplayName + "' has no stored API key"
}

// keyedProvider is the provider a create body names, with its key.
func (r *request) keyedProvider(store inference.Store, id string) (inference.Provider, string, error) {
	p, err := store.Get(id)
	if err != nil {
		return p, "", r.inferenceFailure(err)
	}
	key, found, err := store.APIKey(p.ID)
	if err != nil {
		return p, "", r.inferenceFailure(err)
	}
	if !found {
		return p, "", fail(http.StatusUnprocessableEntity, "MISSING_CREDENTIAL", noKey(p))
	}
	return p, key, nil
}

// ── what the agent routes answer ────────────────────────────────────────────

type agentCredential struct{ inference.Credential }

func (c agentCredential) MarshalJSON() ([]byte, error) {
	switch c.Type {
	case inference.EnvVarCredential:
		return json.Marshal(struct {
			Type inference.CredentialType `json:"type"`
			Name string                   `json:"name"`
		}{c.Type, c.Name})
	case inference.AgentStoreCredential:
		return json.Marshal(struct {
			Type inference.CredentialType `json:"type"`
			ID   *string                  `json:"id"`
		}{c.Type, c.ID})
	}
	return json.Marshal(struct {
		Type inference.CredentialType `json:"type"`
	}{c.Type})
}

type modelView struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
}

type matchedView struct {
	ID          string `json:"id"`
	LatinName   string `json:"latin_name"`
	DisplayName string `json:"display_name"`
	ModelCount  int    `json:"model_count"`
}

type agentProviderView struct {
	ID               string            `json:"id"`
	SourceProviderID *string           `json:"source_provider_id"`
	Name             string            `json:"name"`
	Format           *inference.Format `json:"format"`
	APIBaseURL       *string           `json:"api_base_url"`
	Credential       agentCredential   `json:"credential"`
	Models           []modelView       `json:"models"`
	Source           inference.Source  `json:"source"`
	Matched          *matchedView      `json:"matched_inference_provider"`
}

// view describes an agent's entry; matched is the inventory provider behind it.
func view(b inference.AgentBinding, matched *inference.Provider) agentProviderView {
	v := agentProviderView{
		ID: b.ID, SourceProviderID: b.SourceProviderID, Name: b.Name, Format: b.Format, APIBaseURL: b.APIBaseURL,
		Credential: agentCredential{b.Credential}, Models: []modelView{}, Source: b.Source,
	}
	for _, m := range b.Models {
		v.Models = append(v.Models, modelView{m.ID, m.Name})
	}
	if matched != nil {
		v.SourceProviderID = &matched.ID
		v.Matched = &matchedView{matched.ID, matched.LatinName, matched.DisplayName, len(matched.Models)}
	}
	return v
}

// views matches each entry to the inventory by its address and key.
func views(providers []inference.AgentBinding, inventory []inference.Keyed, key func(string) (string, bool, error)) ([]agentProviderView, error) {
	out := []agentProviderView{}
	for _, b := range providers {
		agentKey, found, err := key(b.ID)
		if err != nil {
			return nil, err
		}
		var matched *inference.Provider
		if k := inference.Match(inventory, b, agentKey, found); k != nil {
			matched = &k.Provider
		}
		out = append(out, view(b, matched))
	}
	return out, nil
}

var createAgentProviderType = object("CreateAgentProviderRequest", field("inference_provider_id", jsonString))

var updateAgentProviderType = object("UpdateAgentProviderRequest", field("name", optString), field("api_key", optString))

// syncFailure is the answer to a failed re-sync of agent's entry id.
func (r *request) syncFailure(agent, id string, err error) error {
	switch {
	case errors.Is(err, inference.ErrNoAgentProvider):
		return fail(http.StatusNotFound, model.CodeResourceNotFound, agent+" provider '"+id+"' not found")
	case errors.Is(err, inference.ErrUnmanaged):
		return fail(http.StatusUnprocessableEntity, "UNRECOGNIZED_PROVIDER",
			agent+" provider '"+id+"' is not backed by an aghub inference provider")
	}
	return r.inferenceFailure(err)
}

// ── OpenCode ────────────────────────────────────────────────────────────────

func listOpenCode(r *request) (any, error) {
	adapter, err := inference.GlobalOpenCode()
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	inventory, err := adapter.Inventory(r.inventory())
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	state, err := adapter.LoadProviders()
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	out, err := views(state.Providers, inventory, adapter.APIKey)
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	return out, nil
}

func createOpenCode(r *request) (any, error) {
	body, err := r.decode(createAgentProviderType)
	if err != nil {
		return nil, err
	}
	p, key, err := r.keyedProvider(r.inventory(), str(body, "inference_provider_id"))
	if err != nil {
		return nil, err
	}
	adapter, err := inference.GlobalOpenCode()
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	b, err := adapter.AddInventoryProvider(p, key)
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	return created{view(b, nil)}, nil
}

func updateOpenCode(r *request) (any, error) {
	body, err := r.decode(updateAgentProviderType)
	if err != nil {
		return nil, err
	}
	adapter, err := inference.GlobalOpenCode()
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	b, err := adapter.UpdateProvider(r.params["id"], strPtr(body, "name"), strPtr(body, "api_key"))
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	return view(b, nil), nil
}

func deleteOpenCode(r *request) (any, error) {
	adapter, err := inference.GlobalOpenCode()
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	if _, err := adapter.RemoveProvider(r.params["id"]); err != nil {
		return nil, r.inferenceFailure(err)
	}
	return noContent{}, nil
}

func syncOpenCode(r *request) (any, error) {
	adapter, err := inference.GlobalOpenCode()
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	b, p, err := adapter.Resync(r.inventory(), r.params["id"])
	if err != nil {
		return nil, r.syncFailure("OpenCode", r.params["id"], err)
	}
	return view(b, &p), nil
}

// ── Codex ───────────────────────────────────────────────────────────────────

// codex runs a route of Codex's adapter.
func (r *request) codex(run func(inference.Codex, inference.Store) (any, error)) (any, error) {
	adapter, err := inference.GlobalCodex()
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	return run(adapter, r.inventory())
}

func listCodex(r *request) (any, error) {
	return r.codex(func(adapter inference.Codex, store inference.Store) (any, error) {
		inventory, err := store.Keyed()
		if err != nil {
			return nil, r.inferenceFailure(err)
		}
		state, err := adapter.ProfileState(store)
		if err != nil {
			return nil, r.inferenceFailure(err)
		}
		out, err := views(state.Providers, inventory, func(id string) (string, bool, error) { return adapter.APIKey(store, id) })
		if err != nil {
			return nil, r.inferenceFailure(err)
		}
		return out, nil
	})
}

type profileView struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	IsDefault        bool    `json:"is_default"`
	IsActive         bool    `json:"is_active"`
	SelectedProvider string  `json:"selected_provider_id"`
	Model            *string `json:"model"`
}

func (r *request) codexStateView(adapter inference.Codex, store inference.Store) (any, error) {
	inventory, err := store.Keyed()
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	state, err := adapter.ProfileState(store)
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	providers, err := views(state.Providers, inventory, func(id string) (string, bool, error) { return adapter.APIKey(store, id) })
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	profiles := []profileView{}
	for _, p := range state.Profiles {
		profiles = append(profiles, profileView{p.ID, p.Name, p.IsDefault, p.IsActive, p.SelectedProviderID, p.Model})
	}
	return struct {
		ActiveProfileID string              `json:"active_profile_id"`
		Profiles        []profileView       `json:"profiles"`
		Providers       []agentProviderView `json:"providers"`
	}{state.ActiveProfileID, profiles, providers}, nil
}

func codexState(r *request) (any, error) { return r.codex(r.codexStateView) }

func createCodex(r *request) (any, error) {
	body, err := r.decode(createAgentProviderType)
	if err != nil {
		return nil, err
	}
	p, key, err := r.keyedProvider(r.inventory(), str(body, "inference_provider_id"))
	if err != nil {
		return nil, err
	}
	return r.codex(func(adapter inference.Codex, store inference.Store) (any, error) {
		b, err := adapter.AddInventoryProvider(store, p, key)
		if err != nil {
			return nil, r.inferenceFailure(err)
		}
		if _, err := adapter.SetActiveProvider(store, b.ID); err != nil {
			return nil, r.inferenceFailure(err)
		}
		return created{view(b, &p)}, nil
	})
}

func updateCodex(r *request) (any, error) {
	body, err := r.decode(updateAgentProviderType)
	if err != nil {
		return nil, err
	}
	return r.codex(func(adapter inference.Codex, store inference.Store) (any, error) {
		b, err := adapter.UpdateProvider(store, r.params["id"], strPtr(body, "name"), strPtr(body, "api_key"))
		if err != nil {
			return nil, r.inferenceFailure(err)
		}
		return view(b, nil), nil
	})
}

func deleteCodex(r *request) (any, error) {
	return r.codex(func(adapter inference.Codex, store inference.Store) (any, error) {
		if _, err := adapter.RemoveProvider(store, r.params["id"]); err != nil {
			return nil, r.inferenceFailure(err)
		}
		return noContent{}, nil
	})
}

func syncCodex(r *request) (any, error) {
	return r.codex(func(adapter inference.Codex, store inference.Store) (any, error) {
		b, p, err := adapter.Resync(store, r.params["id"])
		if err != nil {
			return nil, r.syncFailure("Codex", r.params["id"], err)
		}
		return view(b, &p), nil
	})
}

func clearCodex(r *request) (any, error) {
	return r.codex(func(adapter inference.Codex, store inference.Store) (any, error) {
		if _, err := adapter.ClearActiveProvider(store); err != nil {
			return nil, r.inferenceFailure(err)
		}
		return noContent{}, nil
	})
}

func updateCodexProfile(r *request) (any, error) {
	body, err := r.decode(object("UpdateCodexActiveProfileRequest", field("profile_id", jsonString)))
	if err != nil {
		return nil, err
	}
	return r.codex(func(adapter inference.Codex, store inference.Store) (any, error) {
		if _, err := adapter.SetActiveProfile(store, str(body, "profile_id")); err != nil {
			return nil, r.inferenceFailure(err)
		}
		return r.codexStateView(adapter, store)
	})
}

func updateCodexProfileProvider(r *request) (any, error) {
	body, err := r.decode(object("UpdateCodexProfileProviderRequest", field("provider_id", jsonString)))
	if err != nil {
		return nil, err
	}
	return r.codex(func(adapter inference.Codex, store inference.Store) (any, error) {
		if _, err := adapter.SetProfileProvider(store, r.params["profile_id"], str(body, "provider_id")); err != nil {
			return nil, r.inferenceFailure(err)
		}
		return r.codexStateView(adapter, store)
	})
}

// ── Claude Code ─────────────────────────────────────────────────────────────

// claude runs a route of Claude's adapter.
func (r *request) claude(run func(inference.Claude, inference.Store) (any, error)) (any, error) {
	adapter, err := inference.GlobalClaude()
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	return run(adapter, r.inventory())
}

func (r *request) claudeStateView(adapter inference.Claude, store inference.Store) (any, error) {
	state, err := adapter.BindingsState(store)
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	inventory, err := store.Keyed()
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	providers := []agentProviderView{}
	for _, b := range state.Providers {
		// By id here: a binding names its provider.
		var matched *inference.Provider
		if id := b.SourceProviderID; id != nil && *id != "" {
			if i := slices.IndexFunc(inventory, func(k inference.Keyed) bool { return k.Provider.ID == *id }); i >= 0 {
				matched = &inventory[i].Provider
			}
		}
		providers = append(providers, view(b, matched))
	}
	active, err := adapter.ActiveProviderID(store)
	if err != nil {
		return nil, r.inferenceFailure(err)
	}
	return struct {
		Providers      []agentProviderView `json:"providers"`
		ActiveProvider string              `json:"active_provider_id"`
	}{providers, active}, nil
}

func claudeState(r *request) (any, error) { return r.claude(r.claudeStateView) }

func createClaude(r *request) (any, error) {
	body, err := r.decode(createAgentProviderType)
	if err != nil {
		return nil, err
	}
	p, key, err := r.keyedProvider(r.inventory(), str(body, "inference_provider_id"))
	if err != nil {
		return nil, err
	}
	return r.claude(func(adapter inference.Claude, store inference.Store) (any, error) {
		b, err := adapter.AddBinding(store, p, key, true)
		if err != nil {
			return nil, r.inferenceFailure(err)
		}
		return created{view(b, &p)}, nil
	})
}

func updateClaude(r *request) (any, error) {
	body, err := r.decode(updateAgentProviderType)
	if err != nil {
		return nil, err
	}
	return r.claude(func(adapter inference.Claude, store inference.Store) (any, error) {
		if strPtr(body, "name") != nil {
			return nil, fail(http.StatusBadRequest, model.CodeUnsupportedOperation, "Claude provider name cannot be changed")
		}
		if err := adapter.RekeyAndActivate(store, r.params["id"], strPtr(body, "api_key")); err != nil {
			return nil, r.inferenceFailure(err)
		}
		return r.claudeStateView(adapter, store)
	})
}

func syncClaude(r *request) (any, error) {
	return r.claude(func(adapter inference.Claude, store inference.Store) (any, error) {
		b, p, err := adapter.ResyncBinding(store, r.params["id"])
		if errors.Is(err, inference.ErrNoStoredKey) {
			return nil, fail(http.StatusUnprocessableEntity, "MISSING_CREDENTIAL", noKey(p))
		}
		if err != nil {
			return nil, r.inferenceFailure(err)
		}
		return view(b, &p), nil
	})
}

func deleteClaude(r *request) (any, error) {
	return r.claude(func(adapter inference.Claude, store inference.Store) (any, error) {
		if _, err := adapter.RemoveBinding(store, r.params["id"]); err != nil {
			return nil, r.inferenceFailure(err)
		}
		return noContent{}, nil
	})
}

func clearClaude(r *request) (any, error) {
	return r.claude(func(adapter inference.Claude, _ inference.Store) (any, error) {
		if err := adapter.ClearProviderConfig(); err != nil {
			return nil, r.inferenceFailure(err)
		}
		return noContent{}, nil
	})
}

// ── presets ─────────────────────────────────────────────────────────────────

type preset struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	APIBaseURL string   `json:"api_base_url"`
	Format     string   `json:"format"`
	Models     []string `json:"models"`
	Logo       string   `json:"logo"`
	Homepage   *string  `json:"homepage,omitempty"`
}

// presetsFrom reads the models.dev catalog: the providers with an address and a
// format we speak, by name.
func presetsFrom(catalog io.Reader) ([]preset, error) {
	var providers map[string]*struct {
		ID     *string                    `json:"id"`
		Name   *string                    `json:"name"`
		NPM    string                     `json:"npm"`
		API    *string                    `json:"api"`
		Doc    *string                    `json:"doc"`
		Models map[string]json.RawMessage `json:"models"`
	}
	if err := json.NewDecoder(catalog).Decode(&providers); err != nil {
		return nil, err
	}
	var out []preset
	for _, key := range slices.Sorted(maps.Keys(providers)) {
		p := providers[key]
		if p == nil || p.ID == nil || p.Name == nil {
			return nil, errors.New("not a models.dev catalog")
		}
		address := map[string]string{"anthropic": "https://api.anthropic.com", "openai": "https://api.openai.com/v1"}[*p.ID]
		if p.API != nil {
			address = *p.API
		}
		format := map[string]string{"@ai-sdk/anthropic": "anthropic", "@ai-sdk/openai": "openai_responses",
			"@ai-sdk/openai-compatible": "openai_completions"}[p.NPM]
		if p.API == nil && address == "" || format == "" {
			continue
		}
		models := slices.Sorted(maps.Keys(p.Models))
		if models == nil {
			models = []string{}
		}
		out = append(out, preset{*p.ID, *p.Name, address, format, models, *p.ID, p.Doc})
	}
	slices.SortStableFunc(out, func(a, b preset) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

// vendoredPresets is presetsFrom of the catalog the Rust build ships, gzipped.
//
//go:embed data/presets.json.gz
var vendoredPresets []byte

var (
	presetsURL    = "https://models.dev/api.json"
	presetsClient = &http.Client{Timeout: 8 * time.Second}
)

// catalogLimit bounds an answer the server holds in memory.
const catalogLimit = 16 << 20

func fetchPresets(r *request) ([]preset, error) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, presetsURL, nil)
	if err != nil {
		return nil, err
	}
	response, err := presetsClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 {
		return nil, errors.New(response.Status)
	}
	return presetsFrom(io.LimitReader(response.Body, catalogLimit))
}

// listPresets asks models.dev, and answers the vendored list when that fails.
func listPresets(r *request) (any, error) {
	if presets, err := fetchPresets(r); err == nil && len(presets) > 0 {
		return presets, nil
	}
	unzipped, err := gzip.NewReader(bytes.NewReader(vendoredPresets))
	if err != nil {
		return nil, internal(err.Error())
	}
	text, err := io.ReadAll(unzipped)
	if err != nil {
		return nil, internal(err.Error())
	}
	return json.RawMessage(text), nil
}
