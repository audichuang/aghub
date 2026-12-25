package inference

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/format"
	"github.com/audichuang/aghub/go/internal/jsonc"
)

// Codex keeps providers in config.toml: the port of codex/.

const (
	codexID = "codex"
	// CodexDefaultProfileID is the implicit top-level profile.
	CodexDefaultProfileID = "default"
	openaiID              = "openai"
	wireAPIResponses      = "responses"
)

// Codex is the adapter for one config.toml and the auth.json beside it.
type Codex struct{ ConfigPath, AuthPath string }

// CodexProfile is the effective selection of one profile.
type CodexProfile struct {
	ID, Name            string
	IsDefault, IsActive bool
	SelectedProviderID  string
	Model               *string
}

// CodexState is the providers with profile routing.
type CodexState struct {
	ActiveProfileID string
	Profiles        []CodexProfile
	Providers       []AgentBinding
}

// NewCodex manages the config.toml at path.
func NewCodex(path string) Codex {
	dir, _ := filepath.Split(path)
	return Codex{ConfigPath: path, AuthPath: dir + "auth.json"}
}

// GlobalCodex manages $CODEX_HOME, else ~/.codex.
func GlobalCodex() (Codex, error) {
	home, err := baseDir("CODEX_HOME", ".codex")
	if err != nil {
		return Codex{}, err
	}
	return NewCodex(join(home, "config.toml")), nil
}

// CodexForProject manages a project's .codex/config.toml.
func CodexForProject(root string) Codex { return NewCodex(join(root, ".codex/config.toml")) }

func (Codex) AgentID() string { return codexID }

func (Codex) Capabilities() Capabilities {
	return RegistryCapabilities(ProviderAndModelDefaults, EnvVarInlineOrAgentStoreSupport, ImmutableBuiltIns)
}

func (a Codex) read() (*format.TOMLDocument, error) {
	content, found, err := readText(a.ConfigPath)
	if err != nil || !found {
		return format.NewTOMLDocument(), err
	}
	doc, err := format.ParseTOMLDocument(content)
	if err != nil {
		return nil, invalidConfig(codexID, a.ConfigPath, err.Error())
	}
	return doc, nil
}

func (a Codex) write(doc *format.TOMLDocument) error {
	if err := makeParent(a.ConfigPath); err != nil {
		return err
	}
	return writeText(a.ConfigPath, doc.String())
}

func isReservedCodexID(id string) bool {
	return slices.ContainsFunc([]string{openaiID, "ollama", "lmstudio"}, func(r string) bool { return equalASCIIFold(r, id) })
}

// equalASCIIFold is eq_ignore_ascii_case; strings.EqualFold folds more.
func equalASCIIFold(a, b string) bool { return asciiLower(a) == asciiLower(b) }

func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

func cleanCodexID(id string) (string, error) {
	id, err := cleanRouteID(id)
	if err == nil && isReservedCodexID(id) {
		err = invalidConfig(codexID, "config.toml", "'"+id+"' is a built-in Codex provider id and cannot be managed as a custom provider")
	}
	return id, err
}

func ensureResponses(f *Format) error {
	if f != nil && *f != OpenAIResponses {
		return fmt.Errorf("unsupported inference provider format: Codex only supports openai_responses providers, got %s", *f)
	}
	return nil
}

func optionalString(t *format.TOMLTable, key string) *string {
	if s, ok := t.String(key); ok {
		return &s
	}
	return nil
}

func builtInOpenAI(doc *format.TOMLDocument) AgentBinding {
	return AgentBinding{
		ID: openaiID, Name: "OpenAI", Format: ptr(OpenAIResponses),
		APIBaseURL: firstOf(optionalString(doc.Root, "openai_base_url"), optionalString(doc.Root, "base_url")),
		Credential: Credential{Type: AgentStoreCredential, ID: ptr(openaiID)},
		Models:     []AgentModel{}, Source: SourceBuiltIn,
	}
}

func authorizationHeader(t *format.TOMLTable) (string, bool) {
	headers, ok := t.TableLike("http_headers")
	if !ok {
		return "", false
	}
	return headers.String("Authorization")
}

// externalBinding describes a provider written in config.toml.
func externalBinding(providerID string, t *format.TOMLTable) (AgentBinding, error) {
	id, err := cleanCodexID(providerID)
	if err != nil {
		return AgentBinding{}, err
	}
	b := AgentBinding{ID: id, Name: providerID, APIBaseURL: optionalString(t, "base_url"),
		Credential: Credential{Type: NoCredential}, Models: []AgentModel{}, Source: SourceExternal}
	if name, ok := t.String("name"); ok {
		b.Name = name
	}
	if wire, ok := t.String("wire_api"); !ok || wire == wireAPIResponses {
		b.Format = ptr(OpenAIResponses)
	}
	_, hasHeader := authorizationHeader(t)
	requiresAuth, _ := t.Bool("requires_openai_auth")
	if name, ok := t.String("env_key"); ok {
		b.Credential = Credential{Type: EnvVarCredential, Name: name}
	} else if t.Has("experimental_bearer_token") || hasHeader {
		b.Credential = Credential{Type: InlineCredential}
	} else if requiresAuth || t.Has("auth") {
		b.Credential = Credential{Type: AgentStoreCredential, ID: &providerID}
	}
	return b, nil
}

func externalBindings(doc *format.TOMLDocument) ([]AgentBinding, error) {
	providers := []AgentBinding{builtInOpenAI(doc)}
	table, ok := doc.Root.Table("model_providers")
	if !ok {
		return providers, nil
	}
	for _, id := range table.Keys() {
		provider, ok := table.Table(id)
		if !ok {
			continue
		}
		b, err := externalBinding(id, provider)
		if err != nil {
			return nil, err
		}
		providers = append(providers, b)
	}
	return providers, nil
}

func removeAuthorizationHeader(t *format.TOMLTable) {
	if headers, ok := t.TableLike("http_headers"); ok {
		headers.Remove("Authorization")
		if headers.IsEmpty() {
			t.Remove("http_headers")
		}
	}
}

// codexTable is the table of a binding, built on what the config already has.
func codexTable(b AgentBinding, apiKey *string, existing *format.TOMLTable) *format.TOMLTable {
	t := format.NewTOMLTable()
	if existing != nil {
		t = existing.Clone()
	}
	t.SetString("name", b.Name)
	if b.APIBaseURL != nil {
		t.SetString("base_url", *b.APIBaseURL)
	} else {
		t.Remove("base_url")
	}
	t.SetString("wire_api", wireAPIResponses)
	switch b.Credential.Type {
	case EnvVarCredential, InlineCredential:
		t.Remove("env_key")
		t.Remove("requires_openai_auth")
		t.Remove("auth")
		if apiKey != nil {
			t.SetString("experimental_bearer_token", *apiKey)
			removeAuthorizationHeader(t)
		}
	case AgentStoreCredential:
		t.Remove("env_key")
		t.Remove("experimental_bearer_token")
		t.Remove("requires_openai_auth")
		removeAuthorizationHeader(t)
		if !t.Has("auth") {
			t.SetBool("requires_openai_auth", true)
		}
	case NoCredential:
		t.Remove("env_key")
		t.Remove("experimental_bearer_token")
		t.Remove("requires_openai_auth")
		t.Remove("auth")
		removeAuthorizationHeader(t)
	}
	return t
}

func codexProviderTable(doc *format.TOMLDocument, id string) (*format.TOMLTable, bool) {
	providers, ok := doc.Root.Table("model_providers")
	if !ok {
		return nil, false
	}
	return providers.Table(id)
}

func codexProvidersTable(doc *format.TOMLDocument) (*format.TOMLTable, error) {
	if !doc.Root.Has("model_providers") {
		doc.Root.SetTable("model_providers", format.NewTOMLTable())
	}
	if t, ok := doc.Root.Table("model_providers"); ok {
		return t, nil
	}
	return nil, invalidConfig(codexID, "config.toml", "`model_providers` must be a table")
}

func upsertCodex(doc *format.TOMLDocument, b AgentBinding, apiKey *string) error {
	if err := ensureResponses(b.Format); err != nil {
		return err
	}
	existing, _ := codexProviderTable(doc, b.ID)
	table := codexTable(b, apiKey, existing)
	providers, err := codexProvidersTable(doc)
	if err != nil {
		return err
	}
	providers.Insert(b.ID, table)
	return nil
}

// codexRow is Store.BindingFromRow; Codex keeps the key inline.
func codexRow(store Store, row Binding) (AgentBinding, error) {
	b, err := store.BindingFromRow(row)
	if err == nil && b.Credential.Type == EnvVarCredential {
		b.Credential = Credential{Type: InlineCredential}
	}
	return b, err
}

// rowByID returns the agent's binding of that id, nil if it has none.
func rowByID(store Store, agentID, id string) (*Binding, error) {
	rows, err := store.Bindings(agentID)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(rows, func(r Binding) bool { return r.ID == id }); i >= 0 {
		return &rows[i], nil
	}
	return nil, nil
}

// AllProviders merges OpenAI, the config.toml providers and the bound ones.
func (a Codex) AllProviders(store Store, doc *format.TOMLDocument) ([]AgentBinding, error) {
	providers, err := externalBindings(doc)
	if err != nil {
		return nil, err
	}
	rows, err := store.Bindings(codexID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		b, err := codexRow(store, row)
		if err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(providers, func(p AgentBinding) bool { return p.ID == b.ID }); i >= 0 {
			providers[i] = b
		} else {
			providers = append(providers, b)
		}
	}
	return providers, nil
}

func activeProfile(doc *format.TOMLDocument) string {
	if id, ok := doc.Root.String("profile"); ok {
		return id
	}
	return CodexDefaultProfileID
}

func namedProfile(doc *format.TOMLDocument, id string) (*format.TOMLTable, bool) {
	profiles, ok := doc.Root.Table("profiles")
	if !ok || id == CodexDefaultProfileID {
		return nil, false
	}
	return profiles.Table(id)
}

// profileValue is the profile's override, else the top-level value.
func profileValue(doc *format.TOMLDocument, id, key string) *string {
	if profile, ok := namedProfile(doc, id); ok {
		if s, ok := profile.String(key); ok {
			return &s
		}
	}
	return optionalString(doc.Root, key)
}

// ProfileState loads the providers and what each profile selects.
func (a Codex) ProfileState(store Store) (CodexState, error) {
	doc, err := a.read()
	if err != nil {
		return CodexState{}, err
	}
	providers, err := a.AllProviders(store, doc)
	if err != nil {
		return CodexState{}, err
	}
	active := activeProfile(doc)
	ids := []string{CodexDefaultProfileID}
	if profiles, ok := doc.Root.Table("profiles"); ok {
		for _, id := range profiles.Keys() {
			if _, ok := profiles.Table(id); ok && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if !slices.Contains(ids, active) {
		ids = append(ids, active)
	}
	state := CodexState{ActiveProfileID: active, Providers: providers}
	for _, id := range ids {
		p := CodexProfile{ID: id, Name: id, IsDefault: id == CodexDefaultProfileID, IsActive: active == id,
			SelectedProviderID: openaiID, Model: profileValue(doc, id, "model")}
		if p.IsDefault {
			p.Name = "Default"
		}
		if selected := profileValue(doc, id, "model_provider"); selected != nil {
			p.SelectedProviderID = *selected
		}
		state.Profiles = append(state.Profiles, p)
	}
	return state, nil
}

func ensureProfile(doc *format.TOMLDocument, id string) error {
	if _, ok := namedProfile(doc, id); ok || id == CodexDefaultProfileID {
		return nil
	}
	return notFound("codex profile " + id)
}

// SetActiveProfile selects a profile.
func (a Codex) SetActiveProfile(store Store, profileID string) (CodexState, error) {
	id, err := cleanAgentID(profileID)
	if err != nil {
		return CodexState{}, err
	}
	doc, err := a.read()
	if err != nil {
		return CodexState{}, err
	}
	if err := ensureProfile(doc, id); err != nil {
		return CodexState{}, err
	}
	if id == CodexDefaultProfileID {
		doc.Root.Remove("profile")
	} else {
		doc.Root.SetString("profile", id)
	}
	if err := a.write(doc); err != nil {
		return CodexState{}, err
	}
	return a.ProfileState(store)
}

// SetActiveProvider selects the provider of the active profile.
func (a Codex) SetActiveProvider(store Store, providerID string) (CodexState, error) {
	doc, err := a.read()
	if err != nil {
		return CodexState{}, err
	}
	return a.SetProfileProvider(store, activeProfile(doc), providerID)
}

// ClearActiveProvider falls back to OpenAI.
func (a Codex) ClearActiveProvider(store Store) (CodexState, error) {
	return a.SetActiveProvider(store, openaiID)
}

// SetProfileProvider selects the provider of one profile.
func (a Codex) SetProfileProvider(store Store, profileID, providerID string) (CodexState, error) {
	var none CodexState
	profileID, err := cleanAgentID(profileID)
	if err != nil {
		return none, err
	}
	providerID, err = cleanRouteID(providerID)
	if err != nil {
		return none, err
	}
	doc, err := a.read()
	if err != nil {
		return none, err
	}
	if err := ensureProfile(doc, profileID); err != nil {
		return none, err
	}
	providers, err := a.AllProviders(store, doc)
	if err != nil {
		return none, err
	}
	current := openaiID
	if v := profileValue(doc, profileID, "model_provider"); v != nil {
		current = *v
	}
	changed, openai := !equalASCIIFold(current, providerID), equalASCIIFold(providerID, openaiID)
	i := slices.IndexFunc(providers, func(p AgentBinding) bool { return p.ID == providerID })
	if !openai && i < 0 {
		return none, notFound(providerID)
	}
	var replacement *string
	if changed && !openai && i >= 0 && len(providers[i].Models) > 0 {
		replacement = &providers[i].Models[0].ID
	}

	target := doc.Root
	if profileID != CodexDefaultProfileID {
		target, _ = namedProfile(doc, profileID)
	}
	// Only the exact spelling means "no override" at the top level.
	if profileID == CodexDefaultProfileID && providerID == openaiID {
		target.Remove("model_provider")
	} else {
		target.SetString("model_provider", providerID)
	}
	if changed {
		if replacement != nil {
			target.SetString("model", *replacement)
		} else if openai {
			target.Remove("model")
		}
	}

	// A bound provider is also written out.
	if i >= 0 && providers[i].Source == SourceCustom {
		row, err := rowByID(store, codexID, providerID)
		if err != nil {
			return none, err
		}
		var apiKey *string
		if row != nil {
			key, stored, err := store.APIKey(row.ProviderID)
			if err != nil {
				return none, err
			}
			if stored {
				apiKey = &key
			}
		}
		if err := upsertCodex(doc, providers[i], apiKey); err != nil {
			return none, err
		}
	}
	if err := a.write(doc); err != nil {
		return none, err
	}
	return a.ProfileState(store)
}

// codexBaseURL appends /v1 to a bare origin.
func codexBaseURL(url string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(url), "/")
	rest := trimmed
	if _, after, ok := strings.Cut(trimmed, "://"); ok {
		rest = after
	}
	if !strings.HasSuffix(trimmed, "/v1") && !strings.Contains(rest, "/") {
		return trimmed + "/v1"
	}
	return trimmed
}

// writeInventory writes an inventory provider under id.
func (a Codex) writeInventory(id string, provider Provider, apiKey string) (AgentBinding, error) {
	b, err := BindingFromInventory(id, provider, Credential{Type: InlineCredential}, SourceCustom)
	if err != nil {
		return b, err
	}
	b.APIBaseURL = ptr(codexBaseURL(*b.APIBaseURL))
	doc, err := a.read()
	if err != nil {
		return b, err
	}
	if err := upsertCodex(doc, b, &apiKey); err != nil {
		return b, err
	}
	return b, a.write(doc)
}

// AddProvider adds or replaces a provider under providerID.
func (a Codex) AddProvider(providerID string, provider Provider, apiKey string) (AgentBinding, error) {
	if err := ensureResponses(&provider.Format); err != nil {
		return AgentBinding{}, err
	}
	if err := ensureAPIKey(apiKey); err != nil {
		return AgentBinding{}, err
	}
	id, err := cleanCodexID(providerID)
	if err != nil {
		return AgentBinding{}, err
	}
	return a.writeInventory(id, provider, apiKey)
}

// AddInventoryProvider writes a provider under its latin name and binds it.
func (a Codex) AddInventoryProvider(store Store, provider Provider, apiKey string) (AgentBinding, error) {
	id, err := cleanCodexID(provider.LatinName)
	if err != nil {
		return AgentBinding{}, err
	}
	b, err := a.writeInventory(id, provider, apiKey)
	if err != nil {
		return AgentBinding{}, err
	}
	row := Binding{ID: id, AgentID: codexID, ProviderID: provider.ID}
	if len(provider.Models) > 0 {
		row.Model = &provider.Models[0]
	}
	if _, err := store.UpsertBinding(row); err != nil {
		return AgentBinding{}, err
	}
	return b, nil
}

// UpdateProvider replaces the key of a bound provider; nothing else is editable.
func (a Codex) UpdateProvider(store Store, providerID string, name, apiKey *string) (AgentBinding, error) {
	var none AgentBinding
	id, err := cleanCodexID(providerID)
	if err != nil {
		return none, err
	}
	row, err := rowByID(store, codexID, id)
	if err != nil {
		return none, err
	}
	if row != nil {
		if name != nil {
			return none, invalidConfig(codexID, a.ConfigPath, "codex binding provider '"+id+"' name cannot be changed via aghub")
		}
		if apiKey != nil {
			if err := ensureAPIKey(*apiKey); err != nil {
				return none, err
			}
			provider, err := store.Get(row.ProviderID)
			if err != nil {
				return none, err
			}
			if err := store.SetAPIKey(provider.ID, *apiKey); err != nil {
				return none, err
			}
		}
		return codexRow(store, *row)
	}
	return none, a.unmanaged(id, "codex provider '"+id+"' is defined in config.toml and cannot be updated via aghub")
}

// unmanaged refuses to change a provider that only config.toml has.
func (a Codex) unmanaged(id, message string) error {
	doc, err := a.read()
	if err != nil {
		return err
	}
	if _, ok := codexProviderTable(doc, id); !ok {
		return notFound(id)
	}
	return invalidConfig(codexID, a.ConfigPath, message)
}

// APIKey is the key Codex would use for a provider.
func (a Codex) APIKey(store Store, providerID string) (string, bool, error) {
	id := strings.TrimRight(strings.TrimSpace(providerID), "/")
	if isReservedCodexID(id) {
		return "", false, nil
	}
	id, err := cleanCodexID(id)
	if err != nil {
		return "", false, err
	}
	row, err := rowByID(store, codexID, id)
	if err != nil {
		return "", false, err
	}
	if row != nil {
		return store.APIKey(row.ProviderID)
	}
	doc, err := a.read()
	if err != nil {
		return "", false, err
	}
	t, ok := codexProviderTable(doc, id)
	if !ok {
		return "", false, nil
	}
	return a.tableKey(t)
}

// tableKey is the key Codex would use for a provider table.
func (a Codex) tableKey(t *format.TOMLTable) (string, bool, error) {
	if shared, _ := t.Bool("requires_openai_auth"); shared && !t.Has("auth") {
		return a.sharedKey()
	}
	if t.Has("auth") {
		return "", false, nil
	}
	if token, ok := t.String("experimental_bearer_token"); ok {
		return token, true, nil
	}
	if name, ok := t.String("env_key"); ok {
		key, ok := envRef(name)
		return key, ok, nil
	}
	header, _ := authorizationHeader(t)
	token, ok := strings.CutPrefix(header, "Bearer ")
	token = strings.TrimSpace(token)
	if !ok || token == "" {
		return "", false, nil
	}
	return token, true, nil
}

// sharedKey is OPENAI_API_KEY of auth.json.
func (a Codex) sharedKey() (string, bool, error) {
	content, found, err := readText(a.AuthPath)
	if err != nil || !found {
		return "", false, err
	}
	v, err := jsonc.Decode([]byte(content), nil)
	if err != nil {
		return "", false, invalidCredentialStore(codexID, a.AuthPath, err.Error())
	}
	auth, _ := v.(*jsonc.Object)
	if key := stringAt(auth, "OPENAI_API_KEY"); key != nil {
		if trimmed := strings.TrimSpace(*key); trimmed != "" {
			return trimmed, true, nil
		}
	}
	return "", false, nil
}

// RemoveProvider unbinds a provider and takes it out of config.toml. A failure
// after the unbinding is not undone, as in Rust.
func (a Codex) RemoveProvider(store Store, providerID string) (AgentBinding, error) {
	var none AgentBinding
	id, err := cleanCodexID(providerID)
	if err != nil {
		return none, err
	}
	row, err := rowByID(store, codexID, id)
	if err != nil {
		return none, err
	}
	if row == nil {
		return none, a.unmanaged(id, "Provider '"+id+"' is defined in config.toml, cannot delete via aghub")
	}
	b, err := codexRow(store, *row)
	if err != nil {
		return none, err
	}
	if _, err := store.DeleteBinding(codexID, row.ID); err != nil {
		return none, err
	}
	doc, err := a.read()
	if err != nil {
		return none, err
	}
	providers, err := codexProvidersTable(doc)
	if err != nil {
		return none, err
	}
	providers.Remove(id)
	clearSelection(doc, id, "model_provider", "model")
	if err := a.write(doc); err != nil {
		return none, err
	}
	return b, nil
}

// clearSelection removes keys at the top level and in the profiles where the
// removed provider is selected.
func clearSelection(doc *format.TOMLDocument, id string, keys ...string) {
	clear := func(t *format.TOMLTable) {
		if selected, ok := t.String("model_provider"); ok && selected == id {
			for _, key := range keys {
				t.Remove(key)
			}
		}
	}
	clear(doc.Root)
	if profiles, ok := doc.Root.Table("profiles"); ok {
		for _, name := range profiles.Keys() {
			if profile, ok := profiles.Table(name); ok {
				clear(profile)
			}
		}
	}
}

// removeUnbound removes the tables no binding owns that hold a deleted
// provider's address and key.
func (a Codex) removeUnbound(store Store, provider Provider, key string) error {
	doc, err := a.read()
	if err != nil {
		return unreadable(a.ConfigPath, key, err)
	}
	providers, ok := doc.Root.TableLike("model_providers")
	if !ok {
		return nil
	}
	var ids []string
	for _, id := range providers.Keys() {
		t, ok := providers.TableLike(id)
		if !ok {
			continue
		}
		if url, ok := t.String("base_url"); !ok || !sameAddress(provider, url) {
			continue
		}
		found, ok, err := a.tableKey(t)
		if err != nil { // only auth.json is read here
			if err := unreadable(a.AuthPath, key, err); err != nil {
				return err
			}
		}
		if ok && found == key {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := store.Bindings(codexID)
	if err != nil {
		return err
	}
	ids = slices.DeleteFunc(ids, func(id string) bool {
		clean, _ := cleanRouteID(id)
		return slices.ContainsFunc(rows, func(r Binding) bool { return r.ID == clean })
	})
	if len(ids) == 0 {
		return nil
	}
	// Rust does not touch the file here, so what stays keeps its bytes.
	before, _, err := readText(a.ConfigPath)
	if err != nil {
		return err
	}
	text, err := editLines(before, func(doc *format.TOMLDocument) {
		providers, ok := doc.Root.TableLike("model_providers")
		if !ok {
			return
		}
		for _, id := range ids {
			providers.Remove(id)
			// The model is the user's own: no binding says it is the provider's.
			clearSelection(doc, id, "model_provider")
		}
	})
	if err != nil {
		return invalidConfig(codexID, a.ConfigPath, err.Error())
	}
	return writeText(a.ConfigPath, text)
}

// editLines applies edit, which only removes lines, and leaves the others byte
// for byte: writing TOML alone loses line endings, a byte order mark and a
// missing final newline. A removed table or key takes the comment directly above
// it along, but not one that a blank line sets apart.
func editLines(before string, edit func(*format.TOMLDocument)) (string, error) {
	rest, marked := strings.CutPrefix(before, "\ufeff")
	lines := slices.Collect(strings.Lines(rest))
	eol := "\n"
	if len(lines) > 0 && strings.HasSuffix(lines[0], "\r\n") {
		eol = "\r\n"
	}
	bare := func(line string) string { return strings.TrimRight(line, "\r\n") }
	blank := func(line string) bool { return strings.TrimSpace(line) == "" }
	aside := func(line string) bool { return blank(line) || strings.HasPrefix(strings.TrimSpace(line), "#") }

	// Blank lines and comments repeat, so each gets its number.
	var numbered strings.Builder
	for i, line := range lines {
		if aside(line) {
			fmt.Fprintf(&numbered, "#%d#", i)
		}
		numbered.WriteString(line)
	}
	doc, err := format.ParseTOMLDocument(numbered.String())
	if err != nil {
		return "", err
	}
	edit(doc)

	out := make([]string, len(lines)+1)
	next := 0
	for line := range strings.Lines(doc.String()) {
		line = bare(line)
		find := func(from int) int {
			for i := from; i < len(lines); i++ {
				if out[i] == "" && bare(lines[i]) == line {
					return i
				}
			}
			return -1
		}
		var i int
		if n, _ := fmt.Sscanf(line, "#%d#", &i); n == 0 {
			// The writer groups dotted keys, so a line may come from further up.
			if i = find(next); i < 0 {
				i = find(0)
			}
		}
		if i < 0 { // an inline table that lost a member
			out[next] += line + eol
			continue
		}
		out[i] += lines[i]
		next = i + 1
	}

	for from := 0; from < len(lines); from++ {
		to := from
		for to < len(lines) && aside(lines[to]) {
			to++
		}
		if to > from && to < len(lines) && out[to] == "" &&
			(from == 0 || out[from-1] != "" || strings.HasPrefix(strings.TrimSpace(lines[to]), "[")) {
			apart := to
			for apart > from && !blank(lines[apart-1]) {
				apart--
			}
			if slices.ContainsFunc(lines[from:apart], func(line string) bool { return !blank(line) }) {
				copy(out[from:apart], lines[from:apart])
			}
		}
		from = to
	}
	text := strings.Join(out, "")
	if marked {
		text = "\ufeff" + text
	}
	return text, nil
}

// LoadProviders reads config.toml alone.
func (a Codex) LoadProviders() (AgentState, error) {
	doc, err := a.read()
	if err != nil {
		return AgentState{}, err
	}
	providers, err := externalBindings(doc)
	if err != nil {
		return AgentState{}, err
	}
	state := AgentState{Providers: providers}
	if model, ok := doc.Root.String("model"); ok {
		state.DefaultModel = Model(model)
		if provider, ok := doc.Root.String("model_provider"); ok && !equalASCIIFold(provider, openaiID) {
			state.DefaultModel = ProviderModel(provider, model)
		}
	}
	return state, nil
}

// SaveProviders rewrites model_providers from the custom providers.
func (a Codex) SaveProviders(state AgentState) error {
	if err := state.Validate(codexID, a.Capabilities()); err != nil {
		return err
	}
	doc, err := a.read()
	if err != nil {
		return err
	}
	existing := format.NewTOMLTable()
	if t, ok := doc.Root.Table("model_providers"); ok {
		existing = t.Clone()
	}
	providers, err := codexProvidersTable(doc)
	if err != nil {
		return err
	}
	providers.Clear()
	for _, b := range state.Providers {
		if b.Source != SourceCustom {
			continue
		}
		if err := ensureResponses(b.Format); err != nil {
			return err
		}
		old, _ := existing.Table(b.ID)
		providers.Insert(b.ID, codexTable(b, nil, old))
	}
	if selection := state.DefaultModel; selection != nil {
		if selection.ProviderID != nil && !equalASCIIFold(*selection.ProviderID, openaiID) {
			doc.Root.SetString("model_provider", *selection.ProviderID)
		} else {
			doc.Root.Remove("model_provider")
		}
		doc.Root.SetString("model", selection.ModelID)
	} else {
		doc.Root.Remove("model_provider")
		doc.Root.Remove("model")
	}
	return a.write(doc)
}
