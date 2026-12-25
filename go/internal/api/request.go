package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// request is what a handler answers. By the time it gets one, the route has
// matched, the caller passed the guard and the agent of the path parsed.
type request struct {
	*http.Request
	server  *server
	params  map[string]string // the path's {name} segments, decoded
	query   []param
	agent   model.AgentType // of {agent}
	body    []byte
	bodyErr error
	archive string     // the uploaded ZIP archiveHeader named, "" = none
	note    *routeNote // shared by the copies of a request
}

type param struct{ name, value string }

func (r *request) parseAgent(name string) (err error) {
	r.agent, err = model.ParseAgent(name)
	return err
}

// unescape decodes %XX and leaves a stray % alone, as Rocket does.
func unescape(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var out []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if b, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				out, i = append(out, byte(b)), i+2
				continue
			}
		}
		out = append(out, s[i])
	}
	return string(out)
}

// parseQuery reads the query as Rocket's form parser does.
func parseQuery(raw string) []param {
	decode := func(s string) string {
		return strings.ToValidUTF8(unescape(strings.ReplaceAll(s, "+", " ")), "\uFFFD")
	}
	var out []param
	for pair := range strings.SplitSeq(raw, "&") {
		if pair == "" {
			continue
		}
		name, value, _ := strings.Cut(pair, "=")
		name = decode(name)
		if i := strings.IndexAny(name, ".["); i >= 0 {
			name = name[:i]
		}
		out = append(out, param{name, decode(value)})
	}
	return out
}

// param is the first query value of name: a parameter that must be there.
func (r *request) param(name string) (string, bool) {
	i := slices.IndexFunc(r.query, func(p param) bool { return p.name == name })
	if i < 0 {
		return "", false
	}
	return r.query[i].value, true
}

// optional is a parameter that may be left out. Rocket reads a repeated one as
// left out, so ?confirm=true&confirm=true confirms nothing.
func (r *request) optional(name string) *string {
	var found *string
	for _, p := range r.query {
		if p.name != name {
			continue
		}
		if found != nil {
			return nil
		}
		found = &p.value
	}
	return found
}

// flag reads a bool as Rocket does: a bare name is true, an unreadable value
// false.
func (r *request) flag(name string) bool {
	v := r.optional(name)
	if v == nil {
		return false
	}
	switch strings.ToLower(*v) {
	case "", "true", "yes", "on":
		return true
	}
	return false
}

// ── scope ───────────────────────────────────────────────────────────────────

// scope is where a request reads or writes: one write target, or "all".
type scope struct {
	all  bool
	root string // "" = no project
	// bare: ?scope=all&project_root= with an empty value. Rust joins "" onto
	// it, so MCP files are read from the working directory, but its
	// containment check fails for "" and project sub-agents are left out.
	bare bool
}

// forMCP is s as the MCP reads see it.
func (s scope) forMCP() scope {
	if s.bare {
		s.root = "."
	}
	return s
}

func (s scope) kind() model.ResourceScope {
	switch {
	case s.all:
		return model.Both
	case s.root != "":
		return model.ProjectOnly
	}
	return model.GlobalOnly
}

var errReadOnlyScope = fail(http.StatusMethodNotAllowed, "READ_ONLY_SCOPE",
	"scope 'all' is read-only; use 'global' or 'project' for write operations")

func (s scope) writable() error {
	if s.all {
		return errReadOnlyScope
	}
	return nil
}

// scope resolves ?scope and ?project_root. No scope means global, unlike the
// CLI: the server's directory is not the caller's project.
func (r *request) scope() (scope, error) {
	name := "global"
	if v := r.optional("scope"); v != nil {
		name = *v
	}
	root := r.optional("project_root")
	if name == "all" {
		if root != nil {
			return scope{all: true, root: *root, bare: *root == ""}, nil
		}
		s := scope{all: true}
		if cwd, err := paths.Getwd(); err == nil {
			s.root = paths.FindProjectRoot(cwd, agents.ProjectMarkers())
		}
		return s, nil
	}
	resolved, err := writeRoot(name, root)
	return scope{root: resolved}, err
}

// writeRoot is the project root of a write target, "" for the global one.
func writeRoot(name string, root *string) (string, error) {
	switch name {
	case "global":
		return "", nil
	case "project":
		if root == nil || strings.TrimSpace(*root) == "" {
			return "", fail(http.StatusBadRequest, "PROJECT_ROOT_REQUIRED", "project scope requires a project root")
		}
		return absolute(*root), nil
	}
	return "", fail(http.StatusBadRequest, model.CodeInvalidScope,
		"Invalid scope '"+name+"'. Use 'global' or 'project'")
}

func absolute(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	cwd, err := paths.Getwd()
	if err != nil {
		return path
	}
	joined := paths.Join(cwd, path)
	if resolved, err := lock.Canonicalize(joined); err == nil {
		return lock.Verbatim(resolved)
	}
	return joined
}

// ── agents ──────────────────────────────────────────────────────────────────

func invalidParam(message string) error {
	return fail(http.StatusBadRequest, "INVALID_PARAM", message)
}

// agentList parses a comma list, as the CLI's -a does.
func agentList(s string) ([]model.AgentType, error) {
	out, err := model.ParseAgentList(s)
	if err != nil {
		return nil, invalidParam(err.Error())
	}
	return out, nil
}

// agentNames parses one agent per element.
func agentNames(names []string) ([]model.AgentType, error) {
	var out []model.AgentType
	for _, name := range names {
		if strings.Contains(name, ",") {
			return nil, invalidParam("invalid agent '" + name + "': comma not allowed")
		}
		parsed, err := agentList(name)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, parsed[0]) {
			out = append(out, parsed[0])
		}
	}
	return out, nil
}

// ── body ────────────────────────────────────────────────────────────────────

// The field types of a JSON body.
var (
	jsonString = &jsonc.Type{Kind: jsonc.String}
	jsonBool   = &jsonc.Type{Kind: jsonc.Bool}

	optString  = &jsonc.Type{Kind: jsonc.String, Optional: true}
	optBool    = &jsonc.Type{Kind: jsonc.Bool, Optional: true}
	optU64     = &jsonc.Type{Kind: jsonc.U64, Optional: true}
	optStrings = &jsonc.Type{Kind: jsonc.List, Optional: true, Elem: jsonString}
)

// object is a struct whose fields have no serde default, so a list must name
// all of them.
func object(name string, fields ...jsonc.Field) *jsonc.Type {
	return &jsonc.Type{Kind: jsonc.Struct, Name: name, Fields: fields, Exact: true}
}

// defaulted is object for a struct whose trailing fields may be left out.
func defaulted(name string, fields ...jsonc.Field) *jsonc.Type {
	return &jsonc.Type{Kind: jsonc.Struct, Name: name, Fields: fields}
}

func field(name string, t *jsonc.Type) jsonc.Field { return jsonc.Field{Name: name, Type: t} }

var errData error = statusError(http.StatusUnprocessableEntity)

// parsing lets one body be parsed at a time: many at the size limit would
// otherwise multiply the peak memory. Parsing waits for nothing else.
var parsing sync.Mutex

// decode reads the JSON body as t: 413 over the limit, 400 when it is not
// JSON, 422 when it is the wrong shape.
func (r *request) decode(t *jsonc.Type) (*jsonc.Object, error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(r.bodyErr, &tooLarge):
		return nil, statusError(http.StatusRequestEntityTooLarge)
	case r.bodyErr != nil || validUTF8(r.body) != nil:
		return nil, statusError(http.StatusBadRequest)
	}
	body := r.body
	r.body = nil // not kept while the mutation waits for its lock
	parsing.Lock()
	defer parsing.Unlock()
	return decodeJSON(body, t)
}

func decodeJSON(data []byte, t *jsonc.Type) (*jsonc.Object, error) {
	v, err := jsonc.Decode(data, t)
	if err != nil {
		for _, data := range []string{"invalid type", "invalid value", "missing field", "duplicate field", "unknown variant", "invalid length"} {
			if strings.HasPrefix(err.Error(), data) {
				return nil, errData
			}
		}
		return nil, statusError(http.StatusBadRequest)
	}
	out, ok := v.(*jsonc.Object)
	if !ok || !complete(out, t) {
		return nil, errData
	}
	return out, nil
}

// complete checks the required fields, which jsonc does not for a struct
// written as a list.
func complete(v any, t *jsonc.Type) bool {
	switch x := v.(type) {
	case *jsonc.Object:
		for _, f := range t.Fields {
			value, ok := x.Get(f.Name)
			if !ok && !f.Type.Optional || ok && value != nil && !complete(value, f.Type) {
				return false
			}
		}
	case []any:
		return t.Elem == nil || !slices.ContainsFunc(x, func(e any) bool { return !complete(e, t.Elem) })
	}
	return true
}

// str is a string member, "" when absent or null.
func str(o *jsonc.Object, name string) string {
	v, _ := o.Get(name)
	s, _ := v.(string)
	return s
}

func strPtr(o *jsonc.Object, name string) *string {
	if v, _ := o.Get(name); v != nil {
		s, _ := v.(string)
		return &s
	}
	return nil
}

func boolPtr(o *jsonc.Object, name string) *bool {
	if v, _ := o.Get(name); v != nil {
		b, _ := v.(bool)
		return &b
	}
	return nil
}

func u64Ptr(o *jsonc.Object, name string) *uint64 {
	v, _ := o.Get(name)
	n, ok := v.(jsonc.Number)
	if !ok {
		return nil
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	if err != nil {
		return nil
	}
	return &u
}

func strList(o *jsonc.Object, name string) []string {
	v, _ := o.Get(name)
	list, _ := v.([]any)
	out := make([]string, len(list))
	for i, e := range list {
		out[i], _ = e.(string)
	}
	return out
}

// ── forwarded git tokens ────────────────────────────────────────────────────

// gitTokensHeader carries the tokens a controller forwards to a remote server:
// base64 of {source: {token, origin?}}. Its value is never logged.
const gitTokensHeader = "X-Aghub-Git-Tokens"

// tokenOrigin pins a token to where it came from.
type tokenOrigin struct {
	Scheme string  `json:"scheme"`
	Host   string  `json:"host"`
	Port   *uint16 `json:"port"`
}

type forwardedToken struct {
	Token  string
	Origin *tokenOrigin
}

// gitTokens reads the header; an absent or malformed one is an empty map.
func (r *request) gitTokens() map[string]forwardedToken {
	header := r.Header.Get(gitTokensHeader)
	if header == "" {
		return nil
	}
	out, ok := parseGitTokens(header)
	if !ok {
		r.server.log.Warnf("ignoring a malformed %s header", gitTokensHeader)
	}
	return out
}

func parseGitTokens(header string) (map[string]forwardedToken, bool) {
	raw, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(header))
	if err != nil || validUTF8(raw) != nil {
		return nil, false
	}
	token := defaulted("ForwardedToken", field("token", jsonString), field("origin",
		&jsonc.Type{Kind: jsonc.Struct, Name: "ResolvedOrigin", Optional: true, Fields: []jsonc.Field{
			field("scheme", jsonString), field("host", jsonString),
			field("port", &jsonc.Type{Kind: jsonc.U32, Optional: true}),
		}}))
	v, err := jsonc.Decode(raw, &jsonc.Type{Kind: jsonc.Map, Elem: token})
	object, isObject := v.(*jsonc.Object)
	if err != nil || !isObject {
		return nil, false
	}
	out := map[string]forwardedToken{}
	for source, v := range object.All() {
		entry, ok := v.(*jsonc.Object)
		if !ok || !complete(entry, token) {
			return nil, false
		}
		forwarded := forwardedToken{Token: str(entry, "token")}
		if o, _ := entry.Get("origin"); o != nil {
			origin, ok := o.(*jsonc.Object)
			if !ok {
				return nil, false
			}
			forwarded.Origin = &tokenOrigin{Scheme: strings.ToLower(str(origin, "scheme")), Host: strings.ToLower(str(origin, "host"))}
			if port := u64Ptr(origin, "port"); port != nil {
				if *port > 65535 {
					return nil, false
				}
				p := uint16(*port)
				forwarded.Origin.Port = &p
			}
		}
		out[source] = forwarded
	}
	return out, true
}
