package inference

import (
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// Deleting a provider first detaches every agent from it, so no config keeps
// pointing at a removed one: the port of cascade.rs.

func bindingsOf(store Store, agentID, providerID string) ([]Binding, error) {
	rows, err := store.Bindings(agentID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(rows, func(r Binding) bool { return r.ProviderID != providerID }), nil
}

// sameAddress reports whether an agent's address is p's: as Rust compares them
// (only p's side normalised), or with both sides normalised the same way. The
// inventory may hold the /v1 form of what was typed, and Rust then left the key
// in the config.
func sameAddress(p Provider, found string) bool {
	want := NormalizeInventoryProvider(p).APIBaseURL
	return strings.TrimRight(strings.TrimSpace(found), "/") == want || openAIBaseURL(found, &p.Format) == want
}

// removeOpenCodeReferences matches by base URL and key: OpenCode has no binding
// rows.
func removeOpenCodeReferences(provider Provider, key string, adapter OpenCode) error {
	state, err := adapter.LoadProviders()
	if err != nil {
		return err
	}
	var ids []string
	for _, binding := range state.Providers {
		agentKey, found, err := adapter.APIKey(binding.ID)
		if err != nil {
			return err
		}
		if found && agentKey == key && binding.APIBaseURL != nil && sameAddress(provider, *binding.APIBaseURL) && !slices.Contains(ids, binding.ID) {
			ids = append(ids, binding.ID)
		}
	}
	for _, id := range ids {
		if _, err := adapter.RemoveProvider(id); err != nil {
			return err
		}
	}
	return nil
}

// DeleteProviderReferences removes Claude's, then Codex's, then OpenCode's
// references. The first error stops it; a done step detached an agent from a
// provider about to go, and a retry continues.
//
// Rust leaves the key in Claude's settings once another model was picked there,
// and in Codex tables that have no binding; both are removed here as OpenCode's
// entries are, by address and key.
func DeleteProviderReferences(store Store, provider Provider, claude Claude, codex Codex, openCode OpenCode) error {
	bound, err := bindingsOf(store, claudeID, provider.ID)
	if err != nil {
		return err
	}
	for _, row := range bound {
		if _, err := claude.RemoveBinding(store, row.ID); err != nil {
			return err
		}
	}
	key, stored, err := store.APIKey(provider.ID)
	if err != nil {
		return err
	}
	if stored {
		if err := claude.removeLeftover(store, provider, key, bound); err != nil {
			for _, row := range bound { // for a retry to know the bound models
				store.UpsertBinding(row)
			}
			return err
		}
	}
	codexBound, err := bindingsOf(store, codexID, provider.ID)
	if err != nil {
		return err
	}
	for _, row := range codexBound {
		if _, err := codex.RemoveProvider(store, row.ID); err != nil {
			return err
		}
	}
	if !stored {
		return nil
	}
	if err := codex.removeUnbound(store, provider, key); err != nil {
		return err
	}
	return removeOpenCodeReferences(provider, key, openCode)
}

// unreadable is the outcome of a config that does not parse: it blocks the
// deletion only when the key is in it, so a broken file of an agent that never
// had this provider stays Rust's business.
func unreadable(path, key string, err error) error {
	if content, _, readErr := readText(path); readErr == nil && strings.Contains(content, key) {
		return err
	}
	return nil
}

// DeleteProviderCascade removes the references, then the row and its key.
func DeleteProviderCascade(store Store, provider Provider) (Provider, error) {
	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return Provider{}, err
	}
	defer held.Release()
	// First of all: an unreachable keyring must leave everything as it was.
	if _, _, err := store.APIKey(provider.ID); err != nil {
		return Provider{}, err
	}
	claude, err := GlobalClaude()
	if err != nil {
		return Provider{}, err
	}
	codex, err := GlobalCodex()
	if err != nil {
		return Provider{}, err
	}
	openCode, err := GlobalOpenCode()
	if err != nil {
		return Provider{}, err
	}
	if err := DeleteProviderReferences(store, provider, claude, codex, openCode); err != nil {
		return Provider{}, err
	}
	return store.Delete(provider.ID)
}
