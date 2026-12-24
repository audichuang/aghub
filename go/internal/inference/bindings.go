package inference

import "fmt"

// Binding ties an agent's provider entry to a provider of the inventory. Which
// one is active is not stored: it is read from the agent's own config.
type Binding struct {
	ID         string
	AgentID    string
	ProviderID string
	Model      *string
}

const selectBinding = "SELECT id, agent_id, inference_provider_id, model FROM agent_provider_bindings"

func decodeBinding(row []any) (b Binding, err error) {
	for i, column := range []struct {
		name string
		into *string
	}{{"id", &b.ID}, {"agent_id", &b.AgentID}, {"inference_provider_id", &b.ProviderID}} {
		if *column.into, err = decodeText(column.name, rustString, row[i]); err != nil {
			return Binding{}, err
		}
	}
	b.Model, err = decodeOptional("model", row[3])
	return b, err
}

func fetchBinding(db *conn, agentID, id string) (Binding, error) {
	row, err := db.first(selectBinding+" WHERE agent_id = ? AND id = ?", agentID, id)
	if err != nil {
		return Binding{}, dbError(err)
	}
	if row == nil {
		return Binding{}, fmt.Errorf("provider not found: %s", id)
	}
	return decodeBinding(row)
}

// BindingFromRow is the provider of a binding, as the agent sees it.
func (s Store) BindingFromRow(b Binding) (AgentBinding, error) {
	p, err := s.Get(b.ProviderID)
	if err != nil {
		return AgentBinding{}, err
	}
	_, stored, err := s.Credentials.APIKey(p.ID)
	if err != nil {
		return AgentBinding{}, err
	}
	credential := Credential{Type: NoCredential}
	if stored {
		credential = Credential{Type: EnvVarCredential, Name: "AGHUB_INFERENCE_API_KEY"}
	}
	return BindingFromInventory(b.ID, p, credential, SourceCustom)
}

// Bindings lists an agent's bindings, oldest first.
func (s Store) Bindings(agentID string) ([]Binding, error) {
	db, err := s.open()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.query(selectBinding+" WHERE agent_id = ? ORDER BY created_at", agentID)
	if err != nil {
		return nil, dbError(err)
	}
	bindings := make([]Binding, len(rows))
	for i, row := range rows {
		if bindings[i], err = decodeBinding(row); err != nil {
			return nil, err
		}
	}
	return bindings, nil
}

// Binding returns one binding of an agent.
func (s Store) Binding(agentID, id string) (Binding, error) {
	db, err := s.open()
	if err != nil {
		return Binding{}, err
	}
	defer db.Close()
	return fetchBinding(db, agentID, id)
}

const insertBinding = "INSERT INTO agent_provider_bindings (id, agent_id, inference_provider_id, model) VALUES (?, ?, ?, ?)"

// CreateBinding binds an existing provider under a new id.
func (s Store) CreateBinding(agentID, providerID string, model *string) (Binding, error) {
	return s.bind(insertBinding, Binding{newID(), agentID, providerID, model})
}

// UpsertBinding creates b, or replaces the agent's binding of the same id.
func (s Store) UpsertBinding(b Binding) (Binding, error) {
	return s.bind(insertBinding+" ON CONFLICT(agent_id, id) DO UPDATE SET inference_provider_id = excluded.inference_provider_id, "+
		"model = excluded.model, updated_at = datetime('now')", b)
}

func (s Store) bind(statement string, b Binding) (Binding, error) {
	db, err := s.open()
	if err != nil {
		return Binding{}, err
	}
	defer db.Close()
	if _, err := fetch(db, b.ProviderID); err != nil {
		return Binding{}, err
	}
	if _, err := db.query(statement, b.ID, b.AgentID, b.ProviderID, b.Model); err != nil {
		return Binding{}, dbError(err)
	}
	return b, nil
}

// UpdateBinding sets a binding's model; nil clears it.
func (s Store) UpdateBinding(agentID, id string, model *string) (Binding, error) {
	db, err := s.open()
	if err != nil {
		return Binding{}, err
	}
	defer db.Close()
	b, err := fetchBinding(db, agentID, id)
	if err != nil {
		return Binding{}, err
	}
	b.Model = model
	if _, err := db.query("UPDATE agent_provider_bindings SET model = ? WHERE agent_id = ? AND id = ?", model, agentID, id); err != nil {
		return Binding{}, dbError(err)
	}
	return b, nil
}

// DeleteBinding removes a binding and returns it.
func (s Store) DeleteBinding(agentID, id string) (Binding, error) {
	db, err := s.open()
	if err != nil {
		return Binding{}, err
	}
	defer db.Close()
	b, err := fetchBinding(db, agentID, id)
	if err != nil {
		return Binding{}, err
	}
	if _, err := db.query("DELETE FROM agent_provider_bindings WHERE agent_id = ? AND id = ?", agentID, id); err != nil {
		return Binding{}, dbError(err)
	}
	return b, nil
}
