package inference

import (
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/atomicfile"
	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// OpenCode keeps providers in opencode.json and /connect keys in auth.json: the
// port of opencode/.

const (
	openCodeID          = "opencode"
	openAICompatibleNPM = "@ai-sdk/openai-compatible"
	openAINPM           = "@ai-sdk/openai"
	anthropicNPM        = "@ai-sdk/anthropic"
)

// OpenCode is the adapter for one opencode.json and auth.json.
type OpenCode struct{ ConfigPath, AuthPath string }

func openCodeAuthPath() (string, error) {
	data, err := baseDir("XDG_DATA_HOME", ".local/share")
	if err != nil {
		return "", err
	}
	return join(data, "opencode/auth.json"), nil
}

// GlobalOpenCode manages the user's config and credentials.
func GlobalOpenCode() (OpenCode, error) {
	config, err := baseDir("XDG_CONFIG_HOME", ".config")
	if err != nil {
		return OpenCode{}, err
	}
	auth, err := openCodeAuthPath()
	return OpenCode{join(config, "opencode/opencode.json"), auth}, err
}

// OpenCodeForProject manages a project's opencode.json.
func OpenCodeForProject(root string) (OpenCode, error) {
	auth, err := openCodeAuthPath()
	return OpenCode{join(root, "opencode.json"), auth}, err
}

// NormalizeInventoryProvider is the provider as it is written to OpenCode.
func NormalizeInventoryProvider(p Provider) Provider {
	p.APIBaseURL = openAIBaseURL(p.APIBaseURL, &p.Format)
	return p
}

// openAIBaseURL gives a bare OpenAI-style origin its /v1.
func openAIBaseURL(url string, f *Format) string {
	trimmed := strings.TrimRight(strings.TrimSpace(url), "/")
	if f == nil || *f == Anthropic {
		return trimmed
	}
	parsed, err := git.SerializeWebURL(trimmed, "/v1")
	if err != nil {
		return trimmed
	}
	return strings.TrimRight(parsed, "/")
}

func (OpenCode) AgentID() string { return openCodeID }

func (OpenCode) Capabilities() Capabilities {
	return RegistryCapabilities(QualifiedModelDefaults, EnvVarInlineOrAgentStoreSupport, OverridableBuiltIns)
}

// The serde types of schema.rs; unknown members are kept.
var (
	optionalText = &jsonc.Type{Kind: jsonc.String, Optional: true}
	// serde_json::Map also reads null, as an empty map; a BTreeMap does not.
	anyMap    = &jsonc.Type{Kind: jsonc.Map, Optional: true}
	modelType = &jsonc.Type{Kind: jsonc.Struct, Name: "OpenCodeModelConfig", Flatten: true, Fields: []jsonc.Field{
		{Name: "id", Type: optionalText}, {Name: "name", Type: optionalText}, {Name: "options", Type: anyMap},
	}}
	providerType = &jsonc.Type{Kind: jsonc.Struct, Name: "OpenCodeProviderConfig", Flatten: true, Fields: []jsonc.Field{
		{Name: "npm", Type: optionalText}, {Name: "name", Type: optionalText}, {Name: "options", Type: anyMap},
		{Name: "models", Type: &jsonc.Type{Kind: jsonc.Map, Elem: modelType}},
	}}
	configType = &jsonc.Type{Kind: jsonc.Struct, Name: "OpenCodeConfig", Optional: true, Flatten: true, Fields: []jsonc.Field{
		{Name: "$schema", Type: optionalText}, {Name: "provider", Type: &jsonc.Type{Kind: jsonc.Map, Elem: providerType}},
		{Name: "model", Type: optionalText}, {Name: "small_model", Type: optionalText},
	}}
	authType = &jsonc.Type{Kind: jsonc.Map, Optional: true}
)

// jsonTokens are what may hold "-0" (strings and comments), and whole numbers,
// so that the "-0" of an exponent such as 1e-0 is not taken for one.
var jsonTokens = regexp.MustCompile(`"(?:\\.|[^"\\])*"|//[^\r\n]*|(?s:/\*.*?\*/)|-?[0-9][0-9.eE+-]*`)

// readAsWritten reads a config LoadProviders accepted, with -0 as jsonc.Patch
// reads it, so that patching it back leaves the arrays holding one alone.
func readAsWritten(path string, t *jsonc.Type) (*jsonc.Object, error) {
	content, _, err := readText(path)
	if err != nil {
		return nil, err
	}
	v, err := jsonc.ParseTyped(jsonTokens.ReplaceAllStringFunc(content, func(token string) string {
		if token == "-0" {
			return "-0.0"
		}
		return token
	}), t)
	object, ok := v.(*jsonc.Object)
	if !ok {
		object = jsonc.NewObject()
	}
	return object, err
}

// readJSONC reads a document as an object, empty for a missing or blank file.
func readJSONC(path string, t *jsonc.Type, invalid func(string, string, string) error) (*jsonc.Object, error) {
	content, found, err := readText(path)
	if err != nil || !found {
		return jsonc.NewObject(), err
	}
	v, err := jsonc.ParseTyped(content, t)
	if err != nil {
		return nil, invalid(openCodeID, path, "JSONC parse error: "+err.Error())
	}
	if o, ok := v.(*jsonc.Object); ok {
		return o, nil
	}
	return jsonc.NewObject(), nil
}

func (a OpenCode) read() (*jsonc.Object, error) {
	return readJSONC(a.ConfigPath, configType, invalidConfig)
}

func (a OpenCode) readAuth() (*jsonc.Object, error) {
	return readJSONC(a.AuthPath, authType, invalidCredentialStore)
}

func sortedKeys(o *jsonc.Object) []string {
	if o == nil {
		return nil
	}
	return slices.Sorted(slices.Values(o.Keys()))
}

// serialized is what serde writes back for a value of type t: declared members
// first and absent ones omitted, maps of declared types sorted.
func serialized(v any, t *jsonc.Type) any {
	o, ok := v.(*jsonc.Object)
	if !ok {
		return v
	}
	out := jsonc.NewObject()
	if t.Kind == jsonc.Map {
		for _, k := range sortedKeys(o) {
			value, _ := o.Get(k)
			out.Set(k, serialized(value, t.Elem))
		}
		return out
	}
	declared := map[string]bool{}
	for _, f := range t.Fields {
		declared[f.Name] = true
		value, ok := o.Get(f.Name)
		if child, isObject := value.(*jsonc.Object); !ok || value == nil || isObject && child.Len() == 0 {
			continue
		}
		if f.Type == anyMap {
			out.Set(f.Name, value)
		} else {
			out.Set(f.Name, serialized(value, f.Type))
		}
	}
	for k, value := range o.All() {
		if !declared[k] {
			out.Set(k, value)
		}
	}
	return out
}

func patched(path string, value *jsonc.Object, invalid func(string, string, string) error) (string, error) {
	existing, _, err := readText(path)
	if err != nil {
		return "", err
	}
	content, err := jsonc.Patch(existing, value)
	if err != nil {
		return "", invalid(openCodeID, path, err.Error())
	}
	return content, nil
}

func (a OpenCode) write(config *jsonc.Object) error {
	if err := makeParent(a.ConfigPath); err != nil {
		return err
	}
	content, err := patched(a.ConfigPath, serialized(config, configType).(*jsonc.Object), invalidConfig)
	if err != nil {
		return err
	}
	return writeText(a.ConfigPath, content)
}

// writeAuth keeps auth.json private to the user.
func (a OpenCode) writeAuth(auth *jsonc.Object) error {
	if err := makeParent(a.AuthPath); err != nil {
		return err
	}
	sorted := jsonc.NewObject()
	for _, k := range sortedKeys(auth) {
		v, _ := auth.Get(k)
		sorted.Set(k, v)
	}
	content, err := patched(a.AuthPath, sorted, invalidCredentialStore)
	if err != nil {
		return err
	}
	if err := atomicfile.WriteFile(a.AuthPath, []byte(content), 0o600); err != nil {
		return ioError(err)
	}
	if err := chmodPrivate(a.AuthPath); err != nil {
		return ioError(err)
	}
	return nil
}

func npmFormat(npm string) *Format {
	switch npm {
	case openAICompatibleNPM:
		return ptr(OpenAICompletions)
	case openAINPM:
		return ptr(OpenAIResponses)
	case anthropicNPM:
		return ptr(Anthropic)
	}
	return nil
}

func envVarName(value string) (string, bool) { return reference(value, "{env:") }

// reference reads "{env:NAME}" and "{file:PATH}".
func reference(value, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(value, prefix)
	if !ok {
		return "", false
	}
	rest, ok = strings.CutSuffix(rest, "}")
	rest = strings.TrimSpace(rest)
	return rest, ok && rest != ""
}

func configBinding(providerID string, provider, auth *jsonc.Object) (AgentBinding, error) {
	id, err := cleanRouteID(providerID)
	if err != nil {
		return AgentBinding{}, err
	}
	options := objectAt(provider, "options")
	b := AgentBinding{ID: id, Name: providerID, Source: SourceCustom, Models: []AgentModel{},
		APIBaseURL: firstOf(stringAt(options, "baseURL"), stringAt(options, "endpoint")),
		Credential: Credential{Type: NoCredential}}
	if name := stringAt(provider, "name"); name != nil {
		b.Name = *name
	}
	if npm := stringAt(provider, "npm"); npm != nil {
		b.Format = npmFormat(*npm)
	}
	if _, ok := auth.Get(providerID); ok {
		b.Credential = Credential{Type: AgentStoreCredential, ID: &providerID}
	} else if key := stringAt(options, "apiKey"); key != nil {
		b.Credential = Credential{Type: InlineCredential}
		if name, ok := envVarName(*key); ok {
			b.Credential = Credential{Type: EnvVarCredential, Name: name}
		}
	}
	models := objectAt(provider, "models")
	for _, modelID := range sortedKeys(models) {
		b.Models = append(b.Models, AgentModel{ID: modelID, Name: stringAt(objectAt(models, modelID), "name")})
	}
	return b, nil
}

func authBinding(providerID string, entry any) AgentBinding {
	credential := Credential{Type: NoCredential}
	o, _ := entry.(*jsonc.Object)
	if kind := stringAt(o, "type"); kind != nil && (*kind == "api" || *kind == "oauth" || *kind == "wellknown") {
		credential = Credential{Type: AgentStoreCredential, ID: &providerID}
	}
	return AgentBinding{ID: providerID, Name: providerID, Credential: credential, Models: []AgentModel{}, Source: SourceStoredCredential}
}

func parseSelection(value string) *ModelSelection {
	provider, model, ok := strings.Cut(value, "/")
	if !ok {
		return QualifiedModel(value)
	}
	return &ModelSelection{ProviderID: &provider, ModelID: model, QualifiedModelID: &value}
}

func formatSelection(s ModelSelection) string {
	switch {
	case s.QualifiedModelID != nil:
		return *s.QualifiedModelID
	case s.ProviderID != nil:
		return *s.ProviderID + "/" + s.ModelID
	}
	return s.ModelID
}

// LoadProviders lists the configured providers, then those only auth.json has.
func (a OpenCode) LoadProviders() (AgentState, error) {
	config, err := a.read()
	if err != nil {
		return AgentState{}, err
	}
	auth, err := a.readAuth()
	if err != nil {
		return AgentState{}, err
	}
	var state AgentState
	configured := objectAt(config, "provider")
	for _, id := range sortedKeys(configured) {
		b, err := configBinding(id, objectAt(configured, id), auth)
		if err != nil {
			return AgentState{}, err
		}
		state.Providers = append(state.Providers, b)
	}
	for _, id := range sortedKeys(auth) {
		if _, seen := configured.Get(id); !seen {
			entry, _ := auth.Get(id)
			state.Providers = append(state.Providers, authBinding(id, entry))
		}
	}
	if model := stringAt(config, "model"); model != nil {
		state.DefaultModel = parseSelection(*model)
	}
	if model := stringAt(config, "small_model"); model != nil {
		state.SmallModel = parseSelection(*model)
	}
	return state, nil
}

func cloneObject(o *jsonc.Object) *jsonc.Object {
	if o == nil {
		return jsonc.NewObject()
	}
	return o.Clone()
}

// providerFromBinding applies a binding to what the config already has.
func providerFromBinding(b AgentBinding, existing *jsonc.Object) *jsonc.Object {
	provider := cloneObject(existing)
	if b.Format != nil {
		npm := map[Format]string{Anthropic: anthropicNPM, OpenAICompletions: openAICompatibleNPM, OpenAIResponses: openAINPM}
		provider.Set("npm", npm[*b.Format])
	}
	provider.Set("name", b.Name)
	options := cloneObject(objectAt(provider, "options"))
	if b.APIBaseURL != nil {
		options.Set("baseURL", openAIBaseURL(*b.APIBaseURL, b.Format))
		swapRemove(options, "endpoint")
	} else {
		swapRemove(options, "baseURL")
		swapRemove(options, "endpoint")
	}
	switch b.Credential.Type {
	case EnvVarCredential:
		options.Set("apiKey", "{env:"+b.Credential.Name+"}")
	case AgentStoreCredential, NoCredential:
		swapRemove(options, "apiKey")
	}
	provider.Set("options", options)
	original := objectAt(provider, "models")
	models := jsonc.NewObject()
	for _, m := range b.Models {
		next := cloneObject(objectAt(original, m.ID))
		if m.Name != nil {
			next.Set("name", *m.Name)
		} else {
			next.Delete("name")
		}
		models.Set(m.ID, next)
	}
	provider.Set("models", models)
	return provider
}

// SaveProviders rewrites the configured providers and the default models.
func (a OpenCode) SaveProviders(state AgentState) error {
	if err := state.Validate(openCodeID, a.Capabilities()); err != nil {
		return err
	}
	config, err := a.read()
	if err != nil {
		return err
	}
	original := objectAt(config, "provider")
	providers := jsonc.NewObject()
	for _, b := range state.Providers {
		if b.Source != SourceStoredCredential {
			providers.Set(b.ID, providerFromBinding(b, objectAt(original, b.ID)))
		}
	}
	config.Set("provider", providers)
	for key, selection := range map[string]*ModelSelection{"model": state.DefaultModel, "small_model": state.SmallModel} {
		if selection != nil {
			config.Set(key, formatSelection(*selection))
		} else {
			config.Delete(key)
		}
	}
	return a.write(config)
}

func (a OpenCode) provider(state AgentState, id string) (AgentBinding, bool) {
	i := slices.IndexFunc(state.Providers, func(p AgentBinding) bool { return p.ID == id })
	if i < 0 {
		return AgentBinding{}, false
	}
	return state.Providers[i], true
}

func (a OpenCode) setAuth(providerID, apiKey string) error {
	auth, err := a.readAuth()
	if err != nil {
		return err
	}
	// Keys in the order serde_json::json! builds them.
	auth.Set(providerID, jsonc.NewObject("type", "api", "key", apiKey))
	return a.writeAuth(auth)
}

// AddProvider writes the definition to opencode.json and the key to auth.json.
func (a OpenCode) AddProvider(providerID string, provider Provider, apiKey string) (AgentBinding, error) {
	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return AgentBinding{}, err
	}
	defer held.Release()
	var none AgentBinding
	if err := ensureAPIKey(apiKey); err != nil {
		return none, err
	}
	id, err := cleanRouteID(providerID)
	if err != nil {
		return none, err
	}
	b, err := BindingFromInventory(id, provider, Credential{Type: AgentStoreCredential, ID: &id}, SourceCustom)
	if err != nil {
		return none, err
	}
	state, err := a.LoadProviders()
	if err != nil {
		return none, err
	}
	state.Providers = append(slices.DeleteFunc(state.Providers, func(p AgentBinding) bool { return p.ID == id }), b)
	if err := a.setAuth(id, apiKey); err != nil {
		return none, err
	}
	if err := a.SaveProviders(state); err != nil {
		return none, err
	}
	return b, nil
}

// AddInventoryProvider is AddProvider under the latin name.
func (a OpenCode) AddInventoryProvider(provider Provider, apiKey string) (AgentBinding, error) {
	id, err := cleanRouteID(provider.LatinName)
	if err != nil {
		return AgentBinding{}, err
	}
	return a.AddProvider(id, provider, apiKey)
}

// UpdateProvider changes a provider's display name and key.
func (a OpenCode) UpdateProvider(providerID string, name, apiKey *string) (AgentBinding, error) {
	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return AgentBinding{}, err
	}
	defer held.Release()
	var none AgentBinding
	id, err := cleanRouteID(providerID)
	if err != nil {
		return none, err
	}
	state, err := a.LoadProviders()
	if err != nil {
		return none, err
	}
	current, ok := a.provider(state, id)
	if !ok {
		return none, notFound(id)
	}
	var newName string
	if name != nil {
		if newName = strings.TrimSpace(*name); newName == "" {
			return none, errors.New("provider latin name cannot be empty")
		}
	}
	if apiKey != nil {
		if err := ensureAPIKey(*apiKey); err != nil {
			return none, err
		}
		if err := a.setAuth(id, *apiKey); err != nil {
			return none, err
		}
	}
	if name != nil {
		config, err := a.read()
		if err != nil {
			return none, err
		}
		providers := cloneObject(objectAt(config, "provider"))
		provider := cloneObject(objectAt(providers, id))
		provider.Set("name", newName)
		providers.Set(id, provider)
		config.Set("provider", providers)
		if err := a.write(config); err != nil {
			return none, err
		}
	}
	if state, err = a.LoadProviders(); err != nil {
		return none, err
	}
	if updated, ok := a.provider(state, id); ok {
		return updated, nil
	}
	return current, nil
}

// APIKey is the key OpenCode would use for a provider.
func (a OpenCode) APIKey(providerID string) (string, bool, error) {
	id, err := cleanRouteID(providerID)
	if err != nil {
		return "", false, err
	}
	auth, err := a.readAuth()
	if err != nil {
		return "", false, err
	}
	entry := objectAt(auth, id)
	if kind := stringAt(entry, "type"); kind != nil && *kind == "api" {
		if key := stringAt(entry, "key"); key != nil {
			return *key, true, nil
		}
	}
	config, err := a.read()
	if err != nil {
		return "", false, err
	}
	key := stringAt(objectAt(objectAt(objectAt(config, "provider"), id), "options"), "apiKey")
	if key == nil {
		return "", false, nil
	}
	if name, ok := envVarName(*key); ok {
		value, ok := envRef(name)
		return value, ok, nil
	}
	if path, ok := reference(*key, "{file:"); ok {
		return a.keyFile(path)
	}
	return *key, true, nil
}

// keyFile reads a "{file:…}" key, relative to the config's directory.
func (a OpenCode) keyFile(path string) (string, bool, error) {
	rest, home := strings.CutPrefix(path, "~/")
	var err error
	switch {
	case path == "~":
		path, err = underHome()
	case home:
		path, err = underHome(rest)
	}
	if err != nil {
		return "", false, err
	}
	if !filepath.IsAbs(path) {
		dir, _ := filepath.Split(a.ConfigPath)
		path = dir + path
	}
	// Unlike a config, a missing key file is an error.
	data, err := paths.ReadFile(path)
	if err != nil {
		return "", false, ioError(err)
	}
	if !utf8.Valid(data) {
		return "", false, errors.New("IO error: stream did not contain valid UTF-8")
	}
	key := strings.TrimSpace(string(data))
	return key, key != "", nil
}

// RemoveProvider takes a provider out of opencode.json and auth.json.
func (a OpenCode) RemoveProvider(providerID string) (AgentBinding, error) {
	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return AgentBinding{}, err
	}
	defer held.Release()
	var none AgentBinding
	id, err := cleanRouteID(providerID)
	if err != nil {
		return none, err
	}
	state, err := a.LoadProviders()
	if err != nil {
		return none, err
	}
	removed, ok := a.provider(state, id)
	if !ok {
		return none, notFound(id)
	}
	// Rust saves the whole state back, which rewrites every other entry
	// (endpoint to baseURL, /v1 and name added); only this one is taken out here.
	config, err := readAsWritten(a.ConfigPath, configType)
	if err != nil {
		return none, err
	}
	if providers := objectAt(config, "provider"); providers != nil {
		found := false
		for _, k := range slices.Clone(providers.Keys()) {
			if clean, _ := cleanRouteID(k); clean == id {
				providers.Delete(k)
				found = true
			}
		}
		if found {
			if providers.Len() == 0 {
				config.Delete("provider")
			}
			content, err := patched(a.ConfigPath, config, invalidConfig)
			if err != nil {
				return none, err
			}
			if err := writeText(a.ConfigPath, content); err != nil {
				return none, err
			}
		}
	}
	auth, err := readAsWritten(a.AuthPath, authType)
	if err != nil {
		return none, err
	}
	if _, ok := auth.Get(id); ok {
		auth.Delete(id)
		if err := a.writeAuth(auth); err != nil {
			return none, err
		}
	}
	return removed, nil
}
