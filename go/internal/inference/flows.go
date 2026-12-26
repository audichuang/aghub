package inference

import (
	"errors"
	"strings"

	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// The multi-step flows the HTTP routes run: matching an agent's entry to the
// inventory, and re-syncing or rekeying one.

// ErrNoAgentProvider: the agent has no entry of that id.
var ErrNoAgentProvider = errors.New("agent has no such provider")

// ErrUnmanaged: the agent's entry is not backed by a provider of the inventory.
var ErrUnmanaged = errors.New("not backed by an aghub inference provider")

// ErrNoStoredKey: the provider has no key in the keyring.
var ErrNoStoredKey = errors.New("no stored API key")

// Keyed is a provider of the inventory with its key.
type Keyed struct {
	Provider Provider
	Key      string
}

// Keyed lists the providers that have a key.
func (s Store) Keyed() ([]Keyed, error) {
	providers, err := s.List()
	if err != nil {
		return nil, err
	}
	var out []Keyed
	for _, p := range providers {
		key, found, err := s.APIKey(p.ID)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, Keyed{p, key})
		}
	}
	return out, nil
}

// Match finds the provider an agent's entry was made from: same address and same
// key. nil when the entry has no address or key.
func Match(inventory []Keyed, b AgentBinding, key string, found bool) *Keyed {
	if b.APIBaseURL == nil || !found {
		return nil
	}
	trim := func(url string) string { return strings.TrimRight(strings.TrimSpace(url), "/") }
	for i, k := range inventory {
		if trim(k.Provider.APIBaseURL) == trim(*b.APIBaseURL) && k.Key == key {
			return &inventory[i]
		}
	}
	return nil
}

// normalizedForOpenCode is the inventory as OpenCode writes it.
func normalizedForOpenCode(inventory []Keyed) []Keyed {
	for i := range inventory {
		inventory[i].Provider = NormalizeInventoryProvider(inventory[i].Provider)
	}
	return inventory
}

// Inventory is Keyed with the addresses OpenCode would have written.
func (OpenCode) Inventory(store Store) ([]Keyed, error) {
	inventory, err := store.Keyed()
	if err != nil {
		return nil, err
	}
	return normalizedForOpenCode(inventory), nil
}

// resync writes the matching provider of the inventory over the agent's entry.
func resync(
	providers []AgentBinding, id string, inventory []Keyed,
	key func(string) (string, bool, error),
	add func(string, Provider, string) (AgentBinding, error),
) (AgentBinding, Provider, error) {
	var none AgentBinding
	for _, b := range providers {
		if b.ID != id {
			continue
		}
		agentKey, found, err := key(b.ID)
		if err != nil {
			return none, Provider{}, err
		}
		match := Match(inventory, b, agentKey, found)
		if match == nil {
			return none, Provider{}, ErrUnmanaged
		}
		updated, err := add(id, match.Provider, match.Key)
		return updated, match.Provider, err
	}
	return none, Provider{}, ErrNoAgentProvider
}

// Resync rewrites OpenCode's entry from the inventory.
func (a OpenCode) Resync(store Store, id string) (AgentBinding, Provider, error) {
	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return AgentBinding{}, Provider{}, err
	}
	defer held.Release()
	inventory, err := a.Inventory(store)
	if err != nil {
		return AgentBinding{}, Provider{}, err
	}
	state, err := a.LoadProviders()
	if err != nil {
		return AgentBinding{}, Provider{}, err
	}
	return resync(state.Providers, id, inventory, a.APIKey, a.AddProvider)
}

// Resync rewrites Codex's entry from the inventory.
func (a Codex) Resync(store Store, id string) (AgentBinding, Provider, error) {
	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return AgentBinding{}, Provider{}, err
	}
	defer held.Release()
	inventory, err := store.Keyed()
	if err != nil {
		return AgentBinding{}, Provider{}, err
	}
	state, err := a.ProfileState(store)
	if err != nil {
		return AgentBinding{}, Provider{}, err
	}
	return resync(state.Providers, id, inventory,
		func(id string) (string, bool, error) { return a.APIKey(store, id) }, a.AddProvider)
}

// BindAndActivate adds a provider of the inventory and selects it.
func (a Codex) BindAndActivate(store Store, provider Provider, apiKey string) (AgentBinding, error) {
	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return AgentBinding{}, err
	}
	defer held.Release()
	b, err := a.AddInventoryProvider(store, provider, apiKey)
	if err != nil {
		return AgentBinding{}, err
	}
	_, err = a.SetActiveProvider(store, b.ID)
	return b, err
}

// RekeyAndActivate stores a new key for the provider behind a binding, if one is
// given, and makes the binding the active one.
func (a Claude) RekeyAndActivate(store Store, bindingID string, key *string) error {
	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return err
	}
	defer held.Release()
	if key != nil {
		row, err := store.Binding(claudeID, bindingID)
		if err != nil {
			return err
		}
		p, err := store.Get(row.ProviderID)
		if err != nil {
			return err
		}
		if err := store.SetAPIKey(p.ID, *key); err != nil {
			return err
		}
	}
	_, err = a.SetActiveBinding(store, bindingID)
	return err
}

// ResyncBinding takes the provider's first model into the binding and, when the
// binding is active, writes it to settings.json again. The provider is returned
// with ErrNoStoredKey.
func (a Claude) ResyncBinding(store Store, bindingID string) (AgentBinding, Provider, error) {
	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return AgentBinding{}, Provider{}, err
	}
	defer held.Release()
	var none AgentBinding
	row, err := store.Binding(claudeID, bindingID)
	if err != nil {
		return none, Provider{}, err
	}
	p, err := store.Get(row.ProviderID)
	if err != nil {
		return none, p, err
	}
	active, err := a.ActiveProviderID(store)
	if err != nil {
		return none, p, err
	}
	var model *string
	if len(p.Models) > 0 {
		model = &p.Models[0]
	}
	// The key first, where Rust writes the row first: a sync that answers
	// "no stored API key" has changed nothing.
	var key string
	if active == bindingID {
		var found bool
		if key, found, err = store.APIKey(p.ID); err != nil {
			return none, p, err
		}
		if !found {
			return none, p, ErrNoStoredKey
		}
	}
	if row, err = store.UpdateBinding(claudeID, bindingID, model); err != nil {
		return none, p, err
	}
	if active == bindingID {
		if err := a.SyncActiveBinding(p, key, model); err != nil {
			return none, p, err
		}
	}
	binding, err := store.BindingFromRow(row)
	return binding, p, err
}
