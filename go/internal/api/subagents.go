package api

import (
	"slices"

	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
)

func init() {
	handle("GET /agents/all/sub-agents", allSubAgents)
	handle("GET /agents/{agent}/sub-agents", listSubAgents)
	handle("POST /agents/{agent}/sub-agents", createSubAgent)
	handle("GET /agents/{agent}/sub-agents/{name}", getSubAgent)
	handle("PUT /agents/{agent}/sub-agents/{name}", updateSubAgent)
	handle("DELETE /agents/{agent}/sub-agents/{name}", deleteSubAgent)
	handle("POST /sub-agents/transfer", transferSubAgent)
	handle("POST /sub-agents/reconcile", reconcileSubAgent)
}

type subAgentView struct {
	Name        string              `json:"name"`
	Description *string             `json:"description"`
	Instruction *string             `json:"instruction"`
	SourcePath  *string             `json:"source_path,omitempty"`
	Source      *model.ConfigSource `json:"source,omitempty"`
	Agent       model.AgentType     `json:"agent,omitempty"`
}

func viewSubAgent(a model.SubAgent) subAgentView {
	return subAgentView{Name: a.Name, Description: a.Description, Instruction: a.Instruction,
		SourcePath: a.SourcePath, Source: a.Source}
}

var (
	createSubAgentType = object("CreateSubAgentRequest", field("name", jsonString),
		field("description", jsonString), field("instruction", jsonString))
	updateSubAgentType = object("UpdateSubAgentRequest", field("name", optString),
		field("description", jsonString), field("instruction", jsonString))
)

// supportsSubAgents refuses an agent without sub-agents in s.
func (r *request) supportsSubAgents(s scope) error {
	d := r.manager(s).D
	if d.SubAgents == nil {
		return unsupported("Cannot mutate sub-agent for " + string(r.agent) + " agent")
	}
	return nil
}

// subAgentManager is a loaded manager for a route that writes.
func (r *request) subAgentManager() (*manage.Manager, error) {
	s, err := r.scope()
	if err == nil {
		err = s.writable()
	}
	if err == nil {
		err = r.supportsSubAgents(s)
	}
	if err != nil {
		return nil, err
	}
	m := r.manager(s)
	return m, m.Load()
}

func allSubAgents(r *request) (any, error) {
	s, err := r.scope()
	if err != nil {
		return nil, err
	}
	out := []subAgentView{}
	for _, a := range r.everyAgent(s) {
		for _, sub := range a.SubAgents {
			v := viewSubAgent(sub)
			v.Agent = a.Agent
			out = append(out, v)
		}
	}
	return out, nil
}

func (r *request) readSubAgents() ([]model.SubAgent, error) {
	s, err := r.scope()
	if err == nil {
		err = r.supportsSubAgents(s)
	}
	if err != nil {
		return nil, err
	}
	held, err := r.held(s)
	return held.SubAgents, err
}

func listSubAgents(r *request) (any, error) {
	list, err := r.readSubAgents()
	if err != nil {
		return nil, err
	}
	out := []subAgentView{}
	for _, a := range list {
		out = append(out, viewSubAgent(a))
	}
	return out, nil
}

func getSubAgent(r *request) (any, error) {
	list, err := r.readSubAgents()
	if err != nil {
		return nil, err
	}
	name := r.params["name"]
	i := slices.IndexFunc(list, func(a model.SubAgent) bool { return a.Name == name })
	if i < 0 {
		return nil, model.ResourceNotFound("sub_agent", name)
	}
	return viewSubAgent(list[i]), nil
}

func createSubAgent(r *request) (any, error) {
	body, err := r.decode(createSubAgentType)
	if err != nil {
		return nil, err
	}
	m, err := r.subAgentManager()
	if err != nil {
		return nil, err
	}
	a := model.SubAgent{Name: str(body, "name"), Description: strPtr(body, "description"), Instruction: strPtr(body, "instruction")}
	if err := m.AddSubAgent(a); err != nil {
		return nil, err
	}
	return created{viewSubAgent(a)}, nil
}

func updateSubAgent(r *request) (any, error) {
	body, err := r.decode(updateSubAgentType)
	if err != nil {
		return nil, err
	}
	m, err := r.subAgentManager()
	if err != nil {
		return nil, err
	}
	name := r.params["name"]
	newName := name
	if v := strPtr(body, "name"); v != nil {
		newName = *v
	}
	// The answer after a rename still names the old file, as the Rust one does.
	a, err := m.PatchSubAgent(name, newName, strPtr(body, "description"), strPtr(body, "instruction"))
	if err != nil {
		return nil, err
	}
	return viewSubAgent(a), nil
}

func deleteSubAgent(r *request) (any, error) {
	m, err := r.subAgentManager()
	if err != nil {
		return nil, err
	}
	dryRun := !r.flag("confirm")
	out, err := m.RemoveSubAgent(r.params["name"], dryRun)
	return removalReply(out, dryRun, err)
}

func transferSubAgent(r *request) (any, error) {
	body, err := r.transferBody()
	if err != nil {
		return nil, err
	}
	return manage.TransferSubAgent(body.source, body.destinations, r.server.log)
}

func reconcileSubAgent(r *request) (any, error) {
	body, err := r.reconcileBody()
	if err != nil {
		return nil, err
	}
	return manage.ReconcileSubAgent(body.source, body.added, body.removed, body.confirm, r.server.log)
}
