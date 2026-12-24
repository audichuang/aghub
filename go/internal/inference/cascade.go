package inference

import (
	"slices"
	"strings"
)

// Deleting a provider first detaches every agent from it, so no config keeps
// pointing at a removed one: the port of cascade.rs.

func boundIDs(store Store, agentID, providerID string) ([]string, error) {
	rows, err := store.Bindings(agentID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, row := range rows {
		if row.ProviderID == providerID {
			ids = append(ids, row.ID)
		}
	}
	return ids, nil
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
func removeOpenCodeReferences(store Store, provider Provider, adapter OpenCode) error {
	key, stored, err := store.APIKey(provider.ID)
	if err != nil || !stored {
		return err
	}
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
// references. The first error stops it and nothing is undone: each done step
// detached an agent from a provider about to go, and a retry continues.
func DeleteProviderReferences(store Store, provider Provider, claude Claude, codex Codex, openCode OpenCode) error {
	ids, err := boundIDs(store, claudeID, provider.ID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := claude.RemoveBinding(store, id); err != nil {
			return err
		}
	}
	if ids, err = boundIDs(store, codexID, provider.ID); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := codex.RemoveProvider(store, id); err != nil {
			return err
		}
	}
	return removeOpenCodeReferences(store, provider, openCode)
}

// DeleteProviderCascade removes the references, then the row and its key.
func DeleteProviderCascade(store Store, provider Provider) (Provider, error) {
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
