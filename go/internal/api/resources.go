package api

import (
	"errors"
	"net/http"
	"slices"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
)

// What the MCP and sub-agent routes share.

// removal is the body of a delete.
type removal struct {
	Success      bool     `json:"success"`
	DryRun       bool     `json:"dry_run"`
	Executed     bool     `json:"executed"`
	NeedsConfirm bool     `json:"needs_confirm"`
	Paths        []string `json:"paths"`
	Skipped      []string `json:"skipped"`
	DeletedPath  *string  `json:"deleted_path"`
	Outcome      string   `json:"outcome"`
}

// removalReply answers a planned removal. Deleting what is already gone is a
// success that did nothing; any other failure is reported.
func removalReply(r manage.Removal, dryRun bool, err error) (any, error) {
	if err != nil {
		if !manage.IsNotFound(err) {
			return nil, err
		}
		r = manage.Removal{Absent: true}
	}
	v := r.View(dryRun, "", "")
	return removal{v.Success, v.DryRun, v.Executed, v.NeedsConfirm, v.Paths, v.Skipped, v.DeletedPath, v.Outcome}, nil
}

// manager is the writer of the request's agent in scope s.
func (r *request) manager(s scope) *manage.Manager {
	return manage.New(r.agent, s.root, r.server.log)
}

// held reads what the agent holds in s: one layer, or both with each resource's
// source.
func (r *request) held(s scope) (load.Resources, error) {
	m := r.manager(s)
	if s.all {
		return load.Annotated(m.D, s.root, r.server.log), nil
	}
	err := m.Load()
	return m.Res, err
}

// loaded is a manager ready to write s. A config that is not there yet is empty.
func (r *request) loaded(s scope) (*manage.Manager, error) {
	m := r.manager(s)
	err := m.Load()
	var coded *model.Error
	if errors.As(err, &coded) && coded.Code == model.CodeConfigNotFound {
		err = nil
	}
	return m, err
}

// everyAgent reads all agents in the request's scope.
func (r *request) everyAgent() ([]load.AgentResources, error) {
	s, err := r.scope()
	if err != nil {
		return nil, err
	}
	return load.All(s.kind(), s.root, r.server.log), nil
}

func unsupported(message string) error {
	return fail(http.StatusUnprocessableEntity, model.CodeUnsupportedOperation, message)
}

// ── transfer and reconcile bodies ───────────────────────────────────────────

var (
	targetFields = []jsonc.Field{field("agent", jsonString), field("scope", jsonString), field("project_root", optString)}
	targetType   = object("TargetDto", targetFields...)
	locatorType  = object("ResourceLocatorDto", append(slices.Clip(targetFields), field("name", jsonString))...)

	transferType = object("TransferRequest", field("source", locatorType),
		field("destinations", &jsonc.Type{Kind: jsonc.List, Elem: targetType}))
	reconcileType = object("ReconcileRequest", field("source", locatorType),
		field("added", optStrings), field("removed", optStrings), field("confirm", optBool))
)

// installScope refuses a scope word serde would not read, before anything runs.
func installScope(targets ...any) error {
	for _, t := range targets {
		o, ok := t.(*jsonc.Object)
		if !ok {
			return errData
		}
		if scope := str(o, "scope"); scope != "global" && scope != "project" {
			return errData
		}
	}
	return nil
}

func target(t any) (manage.Target, error) {
	o := t.(*jsonc.Object)
	ids, err := agentNames([]string{str(o, "agent")})
	if err != nil {
		return manage.Target{}, err
	}
	root, err := writeRoot(str(o, "scope"), strPtr(o, "project_root"))
	return manage.Target{Agent: ids[0], Root: root}, err
}

func locator(t any) (manage.Locator, error) {
	at, err := target(t)
	if err != nil {
		return manage.Locator{}, err
	}
	return manage.Locator{Target: at, Name: str(t.(*jsonc.Object), "name")}, nil
}

type transferBody struct {
	source       manage.Locator
	destinations []manage.Target
}

func (r *request) transferBody() (out transferBody, err error) {
	body, err := r.decode(transferType)
	if err != nil {
		return out, err
	}
	source, _ := body.Get("source")
	list, _ := body.Get("destinations")
	destinations, _ := list.([]any)
	if err := installScope(append([]any{source}, destinations...)...); err != nil {
		return out, err
	}
	if out.source, err = locator(source); err != nil {
		return out, err
	}
	for _, d := range destinations {
		t, err := target(d)
		if err != nil {
			return out, err
		}
		out.destinations = append(out.destinations, t)
	}
	return out, nil
}

type reconcileBody struct {
	source         manage.Locator
	added, removed []model.AgentType
	// confirm is required to execute a removal, so a client that never heard
	// of it cannot delete by omission.
	confirm bool
}

func (r *request) reconcileBody() (out reconcileBody, err error) {
	body, err := r.decode(reconcileType)
	if err != nil {
		return out, err
	}
	source, _ := body.Get("source")
	if err := installScope(source); err != nil {
		return out, err
	}
	confirm := boolPtr(body, "confirm")
	out.confirm = confirm != nil && *confirm
	if out.source, err = locator(source); err != nil {
		return out, err
	}
	if out.added, err = agentNames(strList(body, "added")); err != nil {
		return out, err
	}
	out.removed, err = agentNames(strList(body, "removed"))
	return out, err
}
