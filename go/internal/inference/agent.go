package inference

import "fmt"

// How an agent can consume the inventory: the port of agent.rs.

// ProviderMode is how an agent represents provider definitions.
type ProviderMode string

const (
	ClosedSingle ProviderMode = "closed_single" // one implicit slot
	Registry     ProviderMode = "registry"      // named providers
)

// BuiltInSupport describes providers an agent ships with.
type BuiltInSupport struct{ Available, OverrideSupported bool }

var (
	NoBuiltIns          = BuiltInSupport{}
	ImmutableBuiltIns   = BuiltInSupport{Available: true}
	OverridableBuiltIns = BuiltInSupport{Available: true, OverrideSupported: true}
)

// DefaultSupport is what default selection an agent can persist.
type DefaultSupport struct{ Provider, Model, SmallModel, ProviderQualifiedModel bool }

var (
	NoDefaults               = DefaultSupport{}
	ModelOnlyDefaults        = DefaultSupport{Model: true}
	QualifiedModelDefaults   = DefaultSupport{Model: true, SmallModel: true, ProviderQualifiedModel: true}
	ProviderAndModelDefaults = DefaultSupport{Provider: true, Model: true}
)

// CredentialSupport is where an agent can read credentials from.
type CredentialSupport struct{ EnvVarReference, InlineAPIKey, AgentCredentialStore bool }

var (
	EnvVarSupport                   = CredentialSupport{EnvVarReference: true}
	EnvVarOrInlineSupport           = CredentialSupport{EnvVarReference: true, InlineAPIKey: true}
	EnvVarInlineOrAgentStoreSupport = CredentialSupport{EnvVarReference: true, InlineAPIKey: true, AgentCredentialStore: true}
	EnvVarOrAgentStoreSupport       = CredentialSupport{EnvVarReference: true, AgentCredentialStore: true}
)

// Capabilities is one agent's provider management surface.
type Capabilities struct {
	Mode            ProviderMode
	CustomProviders bool
	BuiltIns        BuiltInSupport
	Defaults        DefaultSupport
	Credentials     CredentialSupport
}

// ClosedSingleCapabilities is a single-slot agent.
func ClosedSingleCapabilities(defaults DefaultSupport, credentials CredentialSupport) Capabilities {
	return Capabilities{Mode: ClosedSingle, Defaults: defaults, Credentials: credentials}
}

// RegistryCapabilities is an agent with a provider registry.
func RegistryCapabilities(defaults DefaultSupport, credentials CredentialSupport, builtIns BuiltInSupport) Capabilities {
	return Capabilities{Mode: Registry, CustomProviders: true, BuiltIns: builtIns, Defaults: defaults, Credentials: credentials}
}

// Capability is one flag of Capabilities, named as errors print it.
type Capability string

const (
	CapCustomProviders          Capability = "custom providers"
	CapMultipleProviders        Capability = "multiple providers"
	CapBuiltInProviders         Capability = "built-in providers"
	CapOverrideBuiltInProviders Capability = "built-in provider override"
	CapDefaultProvider          Capability = "default provider"
	CapDefaultModel             Capability = "default model"
	CapSmallModel               Capability = "small model"
	CapProviderQualifiedModel   Capability = "provider-qualified model"
	CapEnvVarCredentials        Capability = "environment variable credentials"
	CapInlineAPIKeyCredentials  Capability = "inline API key credentials"
	CapAgentCredentialStore     Capability = "agent credential store"
)

// Supports reports whether the agent has the capability.
func (c Capabilities) Supports(capability Capability) bool {
	switch capability {
	case CapCustomProviders:
		return c.CustomProviders
	case CapMultipleProviders:
		return c.Mode == Registry
	case CapBuiltInProviders:
		return c.BuiltIns.Available
	case CapOverrideBuiltInProviders:
		return c.BuiltIns.OverrideSupported
	case CapDefaultProvider:
		return c.Defaults.Provider
	case CapDefaultModel:
		return c.Defaults.Model
	case CapSmallModel:
		return c.Defaults.SmallModel
	case CapProviderQualifiedModel:
		return c.Defaults.ProviderQualifiedModel
	case CapEnvVarCredentials:
		return c.Credentials.EnvVarReference
	case CapInlineAPIKeyCredentials:
		return c.Credentials.InlineAPIKey
	case CapAgentCredentialStore:
		return c.Credentials.AgentCredentialStore
	}
	return false
}

// EnsureSupports is the error for a capability the agent lacks.
func (c Capabilities) EnsureSupports(agentID string, capability Capability) error {
	if c.Supports(capability) {
		return nil
	}
	return fmt.Errorf("%s does not support %s", agentID, capability)
}

// CredentialType tags a Credential.
type CredentialType string

const (
	NoCredential         CredentialType = "none"
	EnvVarCredential     CredentialType = "env_var"
	AgentStoreCredential CredentialType = "agent_store"
	InlineCredential     CredentialType = "inline" // stored in the config; redacted
)

// Credential is the reference an agent config holds.
type Credential struct {
	Type CredentialType
	Name string  // of the variable, for EnvVarCredential
	ID   *string // for AgentStoreCredential
}

// Source is where an agent's provider comes from.
type Source string

const (
	SourceClosedSlot       Source = "closed_slot"
	SourceBuiltIn          Source = "built_in"
	SourceCustom           Source = "custom"
	SourceStoredCredential Source = "stored_credential"
	SourceExternal         Source = "external" // in the agent's config, not managed here
)

// AgentModel is a model of an agent provider.
type AgentModel struct {
	ID   string
	Name *string
}

// AgentBinding is a provider as one agent sees it.
type AgentBinding struct {
	ID               string
	SourceProviderID *string // the inventory provider, if any
	Name             string
	Format           *Format
	APIBaseURL       *string
	Credential       Credential
	Models           []AgentModel
	Source           Source
}

// BindingFromInventory describes an inventory provider for an agent.
func BindingFromInventory(id string, p Provider, credential Credential, source Source) (AgentBinding, error) {
	id, err := cleanAgentID(id)
	if err != nil {
		return AgentBinding{}, err
	}
	models := make([]AgentModel, len(p.Models))
	for i, m := range p.Models {
		models[i] = AgentModel{ID: m}
	}
	return AgentBinding{
		ID: id, SourceProviderID: ptr(p.ID), Name: p.DisplayName, Format: ptr(p.Format),
		APIBaseURL: ptr(p.APIBaseURL), Credential: credential, Models: models, Source: source,
	}, nil
}

// ModelSelection is a default model choice.
type ModelSelection struct {
	ProviderID       *string
	ModelID          string
	QualifiedModelID *string
}

// Model selects by model id alone.
func Model(modelID string) *ModelSelection { return &ModelSelection{ModelID: modelID} }

// ProviderModel selects a model of a provider.
func ProviderModel(providerID, modelID string) *ModelSelection {
	return &ModelSelection{ProviderID: &providerID, ModelID: modelID}
}

// QualifiedModel selects one qualified model id.
func QualifiedModel(id string) *ModelSelection {
	return &ModelSelection{ModelID: id, QualifiedModelID: &id}
}

// AgentState is everything loaded from an agent.
type AgentState struct {
	Providers    []AgentBinding
	DefaultModel *ModelSelection
	SmallModel   *ModelSelection
}

// Validate checks the state against what the agent can do.
func (s AgentState) Validate(agentID string, caps Capabilities) error {
	if len(s.Providers) > 1 {
		if err := caps.EnsureSupports(agentID, CapMultipleProviders); err != nil {
			return err
		}
	}
	for _, p := range s.Providers {
		if _, err := cleanAgentID(p.ID); err != nil {
			return err
		}
		needed := map[Source]Capability{SourceBuiltIn: CapBuiltInProviders, SourceCustom: CapCustomProviders,
			SourceStoredCredential: CapAgentCredentialStore}[p.Source]
		if needed != "" {
			if err := caps.EnsureSupports(agentID, needed); err != nil {
				return err
			}
		}
		needed = map[CredentialType]Capability{EnvVarCredential: CapEnvVarCredentials,
			AgentStoreCredential: CapAgentCredentialStore, InlineCredential: CapInlineAPIKeyCredentials}[p.Credential.Type]
		if needed != "" {
			if err := caps.EnsureSupports(agentID, needed); err != nil {
				return err
			}
		}
	}
	for i, selection := range []*ModelSelection{s.DefaultModel, s.SmallModel} {
		if selection == nil {
			continue
		}
		if err := caps.EnsureSupports(agentID, []Capability{CapDefaultModel, CapSmallModel}[i]); err != nil {
			return err
		}
		if selection.QualifiedModelID != nil || selection.ProviderID != nil && !caps.Supports(CapDefaultProvider) {
			if err := caps.EnsureSupports(agentID, CapProviderQualifiedModel); err != nil {
				return err
			}
		}
	}
	return nil
}

// AgentAdapter reads and writes one agent's provider config.
type AgentAdapter interface {
	AgentID() string
	Capabilities() Capabilities
	LoadProviders() (AgentState, error)
	SaveProviders(AgentState) error
}
