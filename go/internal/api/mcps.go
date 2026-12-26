package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/batch"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
)

func init() {
	handle("GET /agents/all/mcps", allMCPs)
	handle("GET /agents/{agent}/mcps", listMCPs)
	handle("POST /agents/{agent}/mcps", createMCP)
	handle("GET /agents/{agent}/mcps/{name}", getMCP)
	handle("PUT /agents/{agent}/mcps/{name}", updateMCP)
	handle("DELETE /agents/{agent}/mcps/{name}", deleteMCP)
	handle("POST /agents/{agent}/mcps/{name}/enable", toggleMCP(true))
	handle("POST /agents/{agent}/mcps/{name}/disable", toggleMCP(false))
	handle("POST /mcps/batch", batchCreateMCP)
	handle("POST /mcps/transfer", transferMCP)
	handle("POST /mcps/reconcile", reconcileMCP)
}

// transportView is a transport on the wire: what is absent is left out.
type transportView struct {
	Type    model.TransportType `json:"type"`
	Command *string             `json:"command,omitempty"`
	Args    []string            `json:"args,omitzero"`
	Env     map[string]string   `json:"env,omitzero"`
	URL     *string             `json:"url,omitempty"`
	Headers map[string]string   `json:"headers,omitzero"`
	Timeout *uint64             `json:"timeout,omitempty"`
}

type mcpView struct {
	Name      string              `json:"name"`
	Enabled   bool                `json:"enabled"`
	Transport transportView       `json:"transport"`
	Timeout   *uint64             `json:"timeout,omitempty"`
	Source    *model.ConfigSource `json:"source,omitempty"`
	Agent     model.AgentType     `json:"agent,omitempty"`
}

func viewMCP(s model.McpServer) mcpView {
	t := s.Transport
	v := transportView{Type: t.Type, Timeout: t.Timeout}
	if t.Type == model.Stdio {
		v.Command, v.Env = &t.Command, t.Env
		v.Args = append([]string{}, t.Args...)
	} else {
		v.URL, v.Headers = &t.URL, t.Headers
	}
	return mcpView{Name: s.Name, Enabled: s.Enabled, Transport: v, Timeout: s.Timeout, Source: s.Source}
}

func viewMCPs(servers []model.McpServer) []mcpView {
	out := []mcpView{}
	for _, s := range servers {
		out = append(out, viewMCP(s))
	}
	return out
}

// ── bodies ──────────────────────────────────────────────────────────────────

var (
	// A transport is judged as soon as it has been read, as serde does.
	rawTransport = &jsonc.Type{Kind: jsonc.Raw, Check: checkShape}
	optTransport = &jsonc.Type{Kind: jsonc.Raw, Optional: true, Check: checkShape}
	optStringMap = &jsonc.Type{Kind: jsonc.Map, Optional: true, Elem: jsonString}

	createType = object("CreateMcpRequest", field("name", jsonString), field("transport", rawTransport), field("timeout", optU64))
	updateType = object("UpdateMcpRequest", field("name", optString), field("transport", optTransport),
		field("enabled", optBool), field("timeout", optU64))
	batchType = object("BatchCreateMcpRequest", field("agents", &jsonc.Type{Kind: jsonc.List, Elem: jsonString}),
		field("mcp", createType))

	stdioType = object("TransportDto", field("type", jsonString), field("command", jsonString),
		field("args", optStrings), field("env", optStringMap), field("timeout", optU64))
	remoteType = object("TransportDto", field("type", jsonString), field("url", jsonString),
		field("headers", optStringMap), field("timeout", optU64))
)

// transportTag is the "type" of an object, or the first element of a list, ""
// when there is no such string. Nothing else of the value is built.
func transportTag(raw []byte) string {
	if len(raw) > 0 && raw[0] == '[' {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.Token() // "["
		first, _ := dec.Token()
		tag, _ := first.(string)
		return tag
	}
	v, err := jsonc.Decode(raw, defaulted("TransportDto", field("type", optString)))
	o, ok := v.(*jsonc.Object)
	if err != nil || !ok {
		return ""
	}
	return str(o, "type")
}

func checkShape(raw []byte) error {
	_, err := transport(raw)
	return err
}

// transport reads the "type"-tagged transport, an object or, as serde also
// takes it, a list that starts with the tag.
func transport(v any) (model.McpTransport, error) {
	var out model.McpTransport
	raw, _ := v.([]byte)
	out.Type = model.TransportType(transportTag(raw))
	t := remoteType
	switch out.Type {
	case model.Stdio:
		t = stdioType
	case model.SSE, model.StreamableHTTP:
	default:
		return out, errData
	}
	// The text passed the scan, so whatever fails now is about its shape.
	o, err := decodeJSON(raw, t)
	if err != nil {
		return out, errData
	}
	pairs := func(name string) map[string]string {
		v, _ := o.Get(name)
		object, ok := v.(*jsonc.Object)
		if !ok {
			return nil
		}
		m := map[string]string{}
		for k, v := range object.All() {
			m[k], _ = v.(string)
		}
		return m
	}
	out.Timeout = u64Ptr(o, "timeout")
	if out.Type == model.Stdio {
		if args, ok := o.Get("args"); ok && args == nil {
			return out, errData
		}
		out.Command, out.Args, out.Env = str(o, "command"), strList(o, "args"), pairs("env")
	} else {
		out.URL, out.Headers = str(o, "url"), pairs("headers")
	}
	return out, nil
}

// checkTransport refuses a zero timeout and an empty command or URL.
func checkTransport(timeout *uint64, t *model.McpTransport) error {
	zero := func(v *uint64) bool { return v != nil && *v == 0 }
	switch {
	case zero(timeout) || t != nil && zero(t.Timeout):
		return model.ValidationFailed("timeout must be greater than 0")
	case t != nil && t.Type == model.Stdio && strings.TrimSpace(t.Command) == "":
		return model.ValidationFailed("command cannot be empty")
	case t != nil && t.Type != model.Stdio && strings.TrimSpace(t.URL) == "":
		return model.ValidationFailed("url cannot be empty")
	}
	return nil
}

type createRequest struct {
	name      string
	transport model.McpTransport
	timeout   *uint64
}

func createBody(o *jsonc.Object) (out createRequest, err error) {
	v, _ := o.Get("transport")
	out.name, out.timeout = str(o, "name"), u64Ptr(o, "timeout")
	out.transport, err = transport(v)
	return out, err
}

func (c createRequest) check() error { return checkTransport(c.timeout, &c.transport) }

// server folds the request's timeout into the transport, which is what the
// dialects write; the transport's own wins.
func (c createRequest) server() model.McpServer {
	t := c.transport
	if t.Timeout == nil {
		t.Timeout = c.timeout
	}
	return model.McpServer{Name: c.name, Enabled: true, Transport: t}
}

// ── handlers ────────────────────────────────────────────────────────────────

// mcpScope is the request's scope, refused when the agent has no MCP config there.
func (r *request) mcpScope() (scope, error) {
	s, err := r.scope()
	if err == nil && !batch.SupportsMCP(r.manager(s).D, s.kind()) {
		err = unsupported("Agent '" + string(r.agent) + "' does not support MCP servers in " + load.ScopeName(s.kind()) + " scope")
	}
	return s.forMCP(), err
}

// writeMCPScope is mcpScope for the routes that write.
func (r *request) writeMCPScope() (scope, error) {
	s, err := r.mcpScope()
	if err == nil {
		err = s.writable()
	}
	return s, err
}

func allMCPs(r *request) (any, error) {
	s, err := r.scope()
	if err != nil {
		return nil, err
	}
	out := []mcpView{}
	for _, a := range r.everyAgent(s.forMCP()) {
		for _, s := range a.Mcps {
			v := viewMCP(s)
			v.Agent = a.Agent
			out = append(out, v)
		}
	}
	return out, nil
}

func listMCPs(r *request) (any, error) {
	s, err := r.mcpScope()
	if err != nil {
		return nil, err
	}
	held, err := r.held(s)
	if err != nil {
		return nil, err
	}
	return viewMCPs(held.Mcps), nil
}

func findMCP(servers []model.McpServer, name string) (any, error) {
	i := slices.IndexFunc(servers, func(s model.McpServer) bool { return s.Name == name })
	if i < 0 {
		return nil, model.ResourceNotFound("mcp", name)
	}
	return viewMCP(servers[i]), nil
}

func getMCP(r *request) (any, error) {
	s, err := r.mcpScope()
	if err != nil {
		return nil, err
	}
	held, err := r.held(s)
	if err != nil {
		return nil, err
	}
	return findMCP(held.Mcps, r.params["name"])
}

func createMCP(r *request) (any, error) {
	body, err := r.decode(createType)
	if err != nil {
		return nil, err
	}
	req, err := createBody(body)
	if err != nil {
		return nil, err
	}
	s, err := r.mcpScope()
	if err != nil {
		return nil, err
	}
	if err := req.check(); err != nil {
		return nil, err
	}
	if err := s.writable(); err != nil {
		return nil, err
	}
	view, err := addMCP(r, s, req)
	if err != nil {
		return nil, err
	}
	return created{view}, nil
}

// addMCP creates the server only when every field survives a reload.
func addMCP(r *request, s scope, req createRequest) (mcpView, error) {
	m, err := r.loaded(s)
	if err != nil {
		return mcpView{}, err
	}
	server := req.server()
	view := viewMCP(server)
	return view, m.AddExactMCP(server)
}

func updateMCP(r *request) (any, error) {
	body, err := r.decode(updateType)
	if err != nil {
		return nil, err
	}
	name, enabled, timeout := strPtr(body, "name"), boolPtr(body, "enabled"), u64Ptr(body, "timeout")
	var replacement *model.McpTransport
	if v, _ := body.Get("transport"); v != nil {
		t, err := transport(v)
		if err != nil {
			return nil, err
		}
		replacement = &t
	}
	s, err := r.mcpScope()
	if err != nil {
		return nil, err
	}
	if err := checkTransport(timeout, replacement); err != nil {
		return nil, err
	}
	if err := s.writable(); err != nil {
		return nil, err
	}
	m := r.manager(s)
	if err := m.Load(); err != nil {
		return nil, err
	}
	updated, err := m.UpdateMCP(r.params["name"], func(server *model.McpServer) error {
		if name != nil {
			server.Name = *name
		}
		if enabled != nil {
			server.Enabled = *enabled
		}
		// A transport sent is a full replacement: the form omits headers and
		// env to clear them.
		if replacement != nil {
			server.Transport = *replacement
			if server.Transport.Timeout == nil {
				server.Transport.Timeout = timeout
			}
		} else if timeout != nil {
			server.Transport.Timeout = timeout
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return viewMCP(updated), nil
}

func deleteMCP(r *request) (any, error) {
	s, err := r.writeMCPScope()
	if err != nil {
		return nil, err
	}
	// Every agent one user action removes from: a shared file may change when
	// all of its readers are named.
	requested := []model.AgentType{r.agent}
	if list := r.optional("agents"); list != nil {
		more, err := agentList(*list)
		if err != nil {
			return nil, err
		}
		for _, id := range more {
			if !slices.Contains(requested, id) {
				requested = append(requested, id)
			}
		}
	}
	dryRun := !r.flag("confirm")
	m := r.manager(s)
	if err := m.Load(); err != nil {
		var coded *model.Error
		if errors.As(err, &coded) && coded.Code == model.CodeConfigNotFound {
			return removalReply(manage.Removal{Absent: true}, dryRun, nil)
		}
		return nil, err
	}
	out, err := m.RemoveMCPSparing(r.params["name"], dryRun, requested)
	return removalReply(out, dryRun, err)
}

func toggleMCP(enabled bool) handler {
	return func(r *request) (any, error) {
		s, err := r.writeMCPScope()
		if err != nil {
			return nil, err
		}
		m := r.manager(s)
		if err := m.Load(); err != nil {
			return nil, err
		}
		if err := m.SetMCPEnabled(r.params["name"], enabled); err != nil {
			return nil, err
		}
		return findMCP(m.Res.Mcps, r.params["name"])
	}
}

func batchCreateMCP(r *request) (any, error) {
	body, err := r.decode(batchType)
	if err != nil {
		return nil, err
	}
	inner, _ := body.Get("mcp")
	o, ok := inner.(*jsonc.Object)
	if !ok {
		return nil, errData
	}
	req, err := createBody(o)
	if err != nil {
		return nil, err
	}
	s, err := r.scope()
	if err != nil {
		return nil, err
	}
	if err := req.check(); err != nil {
		return nil, err
	}
	if err := s.writable(); err != nil {
		return nil, err
	}
	names := strList(body, "agents")
	if len(names) == 0 {
		return nil, invalidParam("agents must not be empty")
	}
	ids, err := agentNames(names)
	if err != nil {
		return nil, err
	}
	return batch.RunMCPCreate(ids, model.WriteScope{ProjectRoot: s.root}, req.name, req.transport,
		func(id model.AgentType) (any, error) {
			one := *r
			one.agent = id
			view, err := addMCP(&one, s, req)
			if err != nil {
				return nil, err
			}
			return view, nil
		})
}

func transferMCP(r *request) (any, error) {
	body, err := r.transferBody()
	if err != nil {
		return nil, err
	}
	return manage.TransferMCP(body.source, body.destinations, r.server.log)
}

func reconcileMCP(r *request) (any, error) {
	body, err := r.reconcileBody()
	if err != nil {
		return nil, err
	}
	return manage.ReconcileMCP(body.source, body.added, body.removed, body.confirm, r.server.log)
}
