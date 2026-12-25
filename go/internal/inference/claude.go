package inference

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
)

// Claude Code keeps one provider in the "env" object of settings.json, so the
// bindings table holds the others: the port of claude/.

const (
	claudeID = "claude"
	// OfficialLoginProviderID is the built-in OAuth login.
	OfficialLoginProviderID = "official_login"

	baseURLEnv         = "ANTHROPIC_BASE_URL"
	claudeKeyEnv       = "ANTHROPIC_API_KEY"
	authTokenEnv       = "ANTHROPIC_AUTH_TOKEN"
	modelEnv           = "ANTHROPIC_MODEL"
	smallFastModelEnv  = "ANTHROPIC_SMALL_FAST_MODEL"
	reasoningModelEnv  = "ANTHROPIC_REASONING_MODEL"
	haikuModelEnv      = "ANTHROPIC_DEFAULT_HAIKU_MODEL"
	sonnetModelEnv     = "ANTHROPIC_DEFAULT_SONNET_MODEL"
	opusModelEnv       = "ANTHROPIC_DEFAULT_OPUS_MODEL"
	modelKey           = "model"
	legacyBaseURLKey   = "apiBaseUrl"
	legacyModelKey     = "primaryModel"
	legacySmallFastKey = "smallFastModel"
)

// Claude is the adapter for Claude Code.
type Claude struct{ ConfigPath string }

// ClaudeConfig is the provider part of settings.json; nil fields are absent.
type ClaudeConfig struct {
	APIBaseURL, APIKey, APIKeyEnvName, Model, HaikuModel, SonnetModel, OpusModel *string
}

// GlobalClaude manages ~/.claude/settings.json.
func GlobalClaude() (Claude, error) {
	path, err := underHome(".claude", "settings.json")
	return Claude{path}, err
}

func (Claude) AgentID() string { return claudeID }

func (Claude) Capabilities() Capabilities {
	return RegistryCapabilities(ModelOnlyDefaults, EnvVarSupport, ImmutableBuiltIns)
}

func (a Claude) read() (any, error) {
	config, _, err := a.readBoth()
	return config, err
}

// readBoth is read with the text the settings came from.
func (a Claude) readBoth() (config any, content string, err error) {
	content, found, err := readText(a.ConfigPath)
	if err != nil || !found {
		return jsonc.NewObject(), content, err
	}
	config, err = jsonc.Decode([]byte(content), nil)
	if err != nil {
		return nil, content, invalidConfig(claudeID, a.ConfigPath, err.Error())
	}
	return config, content, nil
}

func (a Claude) write(config any) error {
	if err := makeParent(a.ConfigPath); err != nil {
		return err
	}
	text, err := output.Marshal(config)
	if err != nil {
		return invalidConfig(claudeID, a.ConfigPath, err.Error())
	}
	return writeText(a.ConfigPath, string(text))
}

// swapRemove is serde_json's Map::remove with preserve_order: the last key
// takes the removed one's place.
func swapRemove(o *jsonc.Object, key string) {
	if _, ok := o.Get(key); !ok {
		return
	}
	keys := slices.Clone(o.Keys())
	i := slices.Index(keys, key)
	keys[i] = keys[len(keys)-1]
	values := map[string]any{}
	for k, v := range o.All() {
		values[k] = v
	}
	for _, k := range slices.Clone(o.Keys()) {
		o.Delete(k)
	}
	for _, k := range keys[:len(keys)-1] {
		o.Set(k, values[k])
	}
}

func objectAt(v any, key string) *jsonc.Object {
	o, _ := v.(*jsonc.Object)
	child, _ := o.Get(key)
	object, _ := child.(*jsonc.Object)
	return object
}

func stringAt(o *jsonc.Object, key string) *string {
	v, _ := o.Get(key)
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

func firstOf(values ...*string) *string {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

func claudeConfigOf(config any) ClaudeConfig {
	root, _ := config.(*jsonc.Object)
	env := objectAt(config, "env")
	model := firstOf(stringAt(root, modelKey), stringAt(env, modelEnv))
	legacy := stringAt(env, smallFastModelEnv)
	c := ClaudeConfig{
		APIBaseURL:  stringAt(env, baseURLEnv),
		Model:       model,
		HaikuModel:  firstOf(stringAt(env, haikuModelEnv), legacy, model),
		SonnetModel: firstOf(stringAt(env, sonnetModelEnv), model, legacy),
		OpusModel:   firstOf(stringAt(env, opusModelEnv), model, legacy),
	}
	for _, name := range []string{authTokenEnv, claudeKeyEnv} {
		if key := stringAt(env, name); key != nil {
			c.APIKey, c.APIKeyEnvName = key, ptr(name)
			break
		}
	}
	return c
}

// ConfigState reads the provider settings.
func (a Claude) ConfigState() (ClaudeConfig, error) {
	config, err := a.read()
	if err != nil {
		return ClaudeConfig{}, err
	}
	return claudeConfigOf(config), nil
}

func keyEnvName(name *string) *string {
	if name != nil && (*name == authTokenEnv || *name == claudeKeyEnv) {
		return name
	}
	return nil
}

func equalOptional(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func resolveClaude(state, current ClaudeConfig) ClaudeConfig {
	changed := !equalOptional(state.Model, current.Model)
	alias := func(explicit, kept *string) *string {
		if state.Model == nil {
			return nil
		}
		if changed {
			kept = nil
		}
		return firstOf(explicit, kept, state.Model)
	}
	resolved := state
	resolved.APIKeyEnvName = nil
	if state.APIKey != nil {
		resolved.APIKeyEnvName = firstOf(keyEnvName(state.APIKeyEnvName), current.APIKeyEnvName, ptr(authTokenEnv))
	}
	resolved.HaikuModel = alias(state.HaikuModel, current.HaikuModel)
	resolved.SonnetModel = alias(state.SonnetModel, current.SonnetModel)
	resolved.OpusModel = alias(state.OpusModel, current.OpusModel)
	return resolved
}

func setOrRemove(o *jsonc.Object, key string, value *string) {
	if value != nil {
		o.Set(key, *value)
	} else {
		swapRemove(o, key)
	}
}

// SaveConfigState writes the provider settings and keeps every other one.
func (a Claude) SaveConfigState(state ClaudeConfig) error {
	config, err := a.read()
	if err != nil {
		return err
	}
	resolved := resolveClaude(state, claudeConfigOf(config))
	if config == nil {
		config = jsonc.NewObject()
	}
	root, ok := config.(*jsonc.Object)
	if !ok { // the Rust build panics here
		return invalidConfig(claudeID, a.ConfigPath, "expected a JSON object")
	}
	setOrRemove(root, modelKey, resolved.Model)
	if _, ok := root.Get("env"); !ok {
		root.Set("env", jsonc.NewObject())
	}
	if env := objectAt(root, "env"); env != nil {
		setOrRemove(env, baseURLEnv, resolved.APIBaseURL)
		swapRemove(env, claudeKeyEnv)
		swapRemove(env, authTokenEnv)
		if resolved.APIKey != nil {
			env.Set(*firstOf(keyEnvName(resolved.APIKeyEnvName), ptr(authTokenEnv)), *resolved.APIKey)
		}
		setOrRemove(env, modelEnv, resolved.Model)
		setOrRemove(env, haikuModelEnv, resolved.HaikuModel)
		setOrRemove(env, sonnetModelEnv, resolved.SonnetModel)
		setOrRemove(env, opusModelEnv, resolved.OpusModel)
		swapRemove(env, smallFastModelEnv)
		swapRemove(env, reasoningModelEnv)
		if env.Len() == 0 {
			swapRemove(root, "env")
		}
	}
	return a.write(root)
}

// ClearProviderConfig removes every override, back to the official login.
func (a Claude) ClearProviderConfig() error {
	config, err := a.read()
	if err != nil {
		return err
	}
	root, _ := config.(*jsonc.Object)
	// Delete keeps the order of what stays; Rust moves the last key into the hole.
	if env := objectAt(config, "env"); env != nil {
		for _, name := range []string{baseURLEnv, claudeKeyEnv, authTokenEnv, modelEnv, smallFastModelEnv,
			reasoningModelEnv, haikuModelEnv, sonnetModelEnv, opusModelEnv} {
			env.Delete(name)
		}
		if env.Len() == 0 {
			root.Delete("env")
		}
	}
	if root != nil {
		for _, key := range []string{modelKey, legacyBaseURLKey, legacyModelKey, legacySmallFastKey} {
			root.Delete(key)
		}
	}
	return a.write(config)
}

// activeRow is the binding whose URL, key and model settings.json holds.
func (a Claude) activeRow(store Store, rows []Binding) (*Binding, error) {
	current, err := a.ConfigState()
	if err != nil {
		return nil, err
	}
	url := ""
	if current.APIBaseURL != nil {
		url = *current.APIBaseURL
	}
	for i, row := range rows {
		provider, err := store.Get(row.ProviderID)
		if err != nil {
			return nil, err
		}
		key, stored, err := store.APIKey(provider.ID)
		if err != nil {
			return nil, err
		}
		sameKey := !stored && current.APIKey == nil || stored && current.APIKey != nil && key == *current.APIKey
		if sameKey && provider.APIBaseURL == url && equalOptional(row.Model, current.Model) {
			return &rows[i], nil
		}
	}
	return nil, nil
}

// BindingsState is the official login and every bound provider.
func (a Claude) BindingsState(store Store) (AgentState, error) {
	rows, err := store.Bindings(claudeID)
	if err != nil {
		return AgentState{}, err
	}
	active, err := a.activeRow(store, rows)
	if err != nil {
		return AgentState{}, err
	}
	state := AgentState{Providers: []AgentBinding{{
		ID: OfficialLoginProviderID, Name: "Official Login", Format: ptr(Anthropic),
		Credential: Credential{Type: AgentStoreCredential, ID: ptr(OfficialLoginProviderID)},
		Models:     []AgentModel{}, Source: SourceBuiltIn,
	}}}
	for _, row := range rows {
		binding, err := store.BindingFromRow(row)
		if err != nil {
			return AgentState{}, err
		}
		state.Providers = append(state.Providers, binding)
	}
	if active != nil && active.Model != nil {
		state.DefaultModel = Model(*active.Model)
	}
	return state, nil
}

// ActiveBindingID is the binding in effect, "" for none.
func (a Claude) ActiveBindingID(store Store) (string, error) {
	rows, err := store.Bindings(claudeID)
	if err != nil {
		return "", err
	}
	row, err := a.activeRow(store, rows)
	if err != nil || row == nil {
		return "", err
	}
	return row.ID, nil
}

// ActiveProviderID is ActiveBindingID, else the official login.
func (a Claude) ActiveProviderID(store Store) (string, error) {
	id, err := a.ActiveBindingID(store)
	if err == nil && id == "" {
		id = OfficialLoginProviderID
	}
	return id, err
}

// AddBinding binds a provider and, if setActive, writes it to settings.json.
func (a Claude) AddBinding(store Store, provider Provider, apiKey string, setActive bool) (AgentBinding, error) {
	var model *string
	if len(provider.Models) > 0 {
		model = &provider.Models[0]
	}
	row, err := store.CreateBinding(claudeID, provider.ID, model)
	if err != nil {
		return AgentBinding{}, err
	}
	if setActive {
		if err := a.SyncActiveBinding(provider, apiKey, model); err != nil {
			store.DeleteBinding(claudeID, row.ID)
			return AgentBinding{}, err
		}
	}
	return store.BindingFromRow(row)
}

// SetActiveBinding switches settings.json to a binding.
func (a Claude) SetActiveBinding(store Store, bindingID string) (AgentState, error) {
	if bindingID == OfficialLoginProviderID {
		if err := a.ClearProviderConfig(); err != nil {
			return AgentState{}, err
		}
		return a.BindingsState(store)
	}
	rows, err := store.Bindings(claudeID)
	if err != nil {
		return AgentState{}, err
	}
	i := slices.IndexFunc(rows, func(r Binding) bool { return r.ID == bindingID })
	if i < 0 {
		return AgentState{}, notFound(bindingID)
	}
	provider, err := store.Get(rows[i].ProviderID)
	if err != nil {
		return AgentState{}, err
	}
	key, stored, err := store.APIKey(provider.ID)
	if err != nil {
		return AgentState{}, err
	}
	if !stored {
		return AgentState{}, notFound(provider.ID)
	}
	if err := a.SyncActiveBinding(provider, key, rows[i].Model); err != nil {
		return AgentState{}, err
	}
	return a.BindingsState(store)
}

// RemoveBinding unbinds, clearing settings.json if the binding was in effect.
func (a Claude) RemoveBinding(store Store, bindingID string) (AgentBinding, error) {
	rows, err := store.Bindings(claudeID)
	if err != nil {
		return AgentBinding{}, err
	}
	active, err := a.activeRow(store, rows)
	if err != nil {
		return AgentBinding{}, err
	}
	row, err := store.Binding(claudeID, bindingID)
	if err != nil {
		return AgentBinding{}, err
	}
	binding, err := store.BindingFromRow(row)
	if err != nil {
		return AgentBinding{}, err
	}
	if _, err := store.DeleteBinding(claudeID, bindingID); err != nil {
		return AgentBinding{}, err
	}
	if active != nil && active.ID == bindingID {
		if err := a.ClearProviderConfig(); err != nil {
			store.UpsertBinding(row)
			return AgentBinding{}, err
		}
	}
	return binding, nil
}

// removeLeftover takes a deleted provider's address and key out of
// settings.json, with the model values that are still the bound ones. Rust does
// not touch the file here, so what stays keeps its bytes.
func (a Claude) removeLeftover(store Store, provider Provider, key string, bound []Binding) error {
	config, content, err := a.readBoth()
	if err != nil {
		return unreadable(a.ConfigPath, key, err)
	}
	root, _ := config.(*jsonc.Object)
	env := objectAt(config, "env")
	if env == nil {
		return nil
	}
	url := stringAt(env, baseURLEnv)
	if url == nil || !sameAddress(provider, *url) {
		return nil
	}
	drop := map[string]bool{}
	for _, name := range []string{authTokenEnv, claudeKeyEnv} {
		if v := stringAt(env, name); v != nil && *v == key {
			drop[name] = true
		}
	}
	if len(drop) == 0 {
		return nil
	}
	// Another bound provider with this address and key owns the settings.
	rows, err := store.Bindings(claudeID)
	if err != nil {
		return err
	}
	for _, row := range rows {
		other, err := store.Get(row.ProviderID)
		if err != nil {
			return err
		}
		if !sameAddress(other, *url) {
			continue
		}
		if k, stored, err := store.APIKey(other.ID); err != nil || stored && k == key {
			return err
		}
	}
	// The address and models stay while another key still uses them.
	dropModel := false
	if (drop[authTokenEnv] || stringAt(env, authTokenEnv) == nil) && (drop[claudeKeyEnv] || stringAt(env, claudeKeyEnv) == nil) {
		drop[baseURLEnv] = true
		isBound := func(v *string) bool {
			return v != nil && slices.ContainsFunc(bound, func(r Binding) bool { return r.Model != nil && *r.Model == *v })
		}
		dropModel = isBound(stringAt(root, modelKey))
		for _, name := range []string{modelEnv, smallFastModelEnv, reasoningModelEnv, haikuModelEnv, sonnetModelEnv, opusModelEnv} {
			if isBound(stringAt(env, name)) {
				drop[name] = true
			}
		}
	}
	text, err := editMembers(content, func(name, value string) (string, bool) {
		if name != "env" || !strings.HasPrefix(value, "{") {
			return value, name != modelKey || !dropModel
		}
		// Parsed above, so it can not fail.
		value, _ = editMembers(value, func(name, value string) (string, bool) { return value, !drop[name] })
		return value, value != "{}"
	})
	if err != nil {
		return invalidConfig(claudeID, a.ConfigPath, err.Error())
	}
	return writeText(a.ConfigPath, text)
}

// editMembers passes every member of the JSON object in text to edit, which
// returns its new value and whether it stays. All other bytes stay.
func editMembers(text string, edit func(name, value string) (string, bool)) (string, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	if _, err := dec.Token(); err != nil {
		return "", err
	}
	open := int(dec.InputOffset())
	out, lead, end := "", "", open
	for first := true; dec.More(); first = false {
		name, err := dec.Token()
		if err != nil {
			return "", err
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return "", err
		}
		start := end + len(text[end:]) - len(strings.TrimLeft(text[end:], " \t\r\n,"))
		separator := text[end:start]
		end = int(dec.InputOffset())
		if first {
			lead = separator
		}
		value, keep := edit(name.(string), string(raw))
		if !keep {
			continue
		}
		if out == "" {
			separator = lead
		}
		out += separator + text[start:end-len(raw)] + value
	}
	closing := strings.LastIndexByte(text, '}')
	if out != "" {
		out += text[end:closing]
	}
	return text[:open] + out + text[closing:], nil
}

// SyncActiveBinding writes a provider into settings.json.
func (a Claude) SyncActiveBinding(provider Provider, apiKey string, model *string) error {
	return a.SaveConfigState(ClaudeConfig{
		APIBaseURL: ptr(provider.APIBaseURL), APIKey: &apiKey, APIKeyEnvName: ptr(authTokenEnv), Model: model,
	})
}

// LoadProviders reads settings.json alone, as one closed slot.
func (a Claude) LoadProviders() (AgentState, error) {
	c, err := a.ConfigState()
	if err != nil {
		return AgentState{}, err
	}
	var state AgentState
	if c.APIBaseURL != nil || c.APIKey != nil {
		credential := Credential{Type: NoCredential}
		if c.APIKey != nil {
			credential = Credential{Type: EnvVarCredential, Name: *firstOf(c.APIKeyEnvName, ptr(authTokenEnv))}
		}
		models := []AgentModel{}
		for _, m := range []*string{c.Model, c.HaikuModel, c.SonnetModel, c.OpusModel} {
			if m != nil && !slices.ContainsFunc(models, func(x AgentModel) bool { return x.ID == *m }) {
				models = append(models, AgentModel{ID: *m})
			}
		}
		state.Providers = []AgentBinding{{
			ID: "primary", Name: "Custom", Format: ptr(Anthropic), APIBaseURL: c.APIBaseURL,
			Credential: credential, Models: models, Source: SourceClosedSlot,
		}}
	}
	if c.Model != nil {
		state.DefaultModel = Model(*c.Model)
	}
	return state, nil
}

// SaveProviders writes the first provider and the default model.
func (a Claude) SaveProviders(state AgentState) error {
	if err := state.Validate(claudeID, a.Capabilities()); err != nil {
		return err
	}
	current, err := a.ConfigState()
	if err != nil {
		return err
	}
	var next ClaudeConfig
	if len(state.Providers) > 0 {
		p := state.Providers[0]
		next.APIBaseURL = p.APIBaseURL
		if p.Credential.Type == EnvVarCredential {
			// The state has no key, so an env-backed one is kept.
			next.APIKey, next.APIKeyEnvName = current.APIKey, ptr(p.Credential.Name)
		}
	}
	if state.DefaultModel != nil {
		next.Model = ptr(state.DefaultModel.ModelID)
	}
	return a.SaveConfigState(next)
}
