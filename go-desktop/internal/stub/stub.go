// Package stub stands in for aghub-api in the UI states: it serves recorded
// answers written from the Rust DTOs in crates/api, or forwards to a running
// aghub-api and holds back or fails what a state needs.
package stub

import (
	"bytes"
	"embed"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed fixtures
var fixtures embed.FS

// Options selects the state the stub puts the UI in.
type Options struct {
	Empty bool          // no skill is installed
	Fail  bool          // reading the skill list and Page's routes answers 500
	Delay time.Duration // held back: reading the skill list, the locks and Page's routes
	// Page is the page whose routes, those with a fixture in its directory, Fail
	// and Delay reach. It changes no answer.
	Page string
	// Undetected leaves no agent detected on the machine.
	Undetected bool
	// Broken is a route, as "skills/lock/global", that answers 500.
	Broken string
	// OpenError is why skills/open fails. It answers 200 with it, as the Rust
	// route does.
	OpenError string

	// Upstream is a running aghub-api that answers instead of the recordings.
	// Empty does not apply to it: run it on an empty home.
	Upstream *url.URL
	// Outdated is a skill that Upstream's update check is made to report as
	// updatable: an isolated aghub-api has no keychain and can only answer
	// "uncheckable".
	Outdated string
}

// Server is an http.Handler standing in for aghub-api under /api/v1.
type Server struct {
	mu   sync.Mutex
	opts Options
}

func New(o Options) *Server { return &Server{opts: o} }

// Set changes the state while serving, so one server covers every screenshot.
func (s *Server) Set(o Options) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opts = o
}

// owners holds the one recording of each route: a second one panics as the
// program starts, whichever file it is in. All of them describe one machine.
var owners = http.NewServeMux()

// recording is what a route answers with, kept in a ServeMux as if it were a
// handler.
type recording struct {
	fixture string
	about   []about
}

// about is the answer to the requests that say something in particular, as the
// real server's would differ: what they send holds sent, or, with none, they
// name a project.
type about struct{ sent, fixture string }

func (recording) ServeHTTP(http.ResponseWriter, *http.Request) {}

// serve answers pattern, as "GET agents/{agent}/sub-agents", with the fixture
// of that name: fixtures/<page>/<name>.json, and <name>.empty.json is what
// Options.Empty answers, where there is one. The first of others that the
// request is about answers instead.
func serve(pattern, fixture string, others ...about) {
	method, route, _ := strings.Cut(pattern, " ")
	owners.Handle(method+" /api/v1/"+route, recording{fixture, others})
}

// inProject is the answer to a request whose query or body names a project.
func inProject(fixture string) about { return about{fixture: fixture} }

// lookup names the fixture answering r.
func lookup(r *http.Request) (name string, ok bool) {
	h, _ := owners.Handler(r)
	found, ok := h.(recording)
	if !ok || len(found.about) == 0 {
		return found.fixture, ok
	}
	var raw []byte
	if r.Body != nil {
		raw, _ = io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
	}
	var body struct {
		Scope       string `json:"scope"`
		ProjectRoot string `json:"project_root"`
	}
	_ = json.Unmarshal(raw, &body) // an empty body names none
	q := r.URL.Query()
	project := q.Get("project_root") != "" || q.Get("scope") == "project" || body.ProjectRoot != "" || body.Scope == "project"
	for _, a := range found.about {
		if a.sent == "" && project || a.sent != "" && bytes.Contains(raw, []byte(a.sent)) {
			return a.fixture, true
		}
	}
	return found.fixture, true
}

func init() {
	serve("GET agents", "agents")
	serve("GET agents/availability", "availability")
	serve("GET agents/disabled", "settings/disabled")
	serve("GET agents/all/skills", "skills", inProject("project/skills"))
	serve("GET skills/lock/global", "lock-global")
	serve("GET skills/check-updates", "check-updates")
	serve("GET skills/usage", "usage")
	serve("GET skills/content", "content")
	serve("GET skills/tree", "tree")
	serve("GET skills/sources", "sources", inProject("project/sources"))
	serve("POST skills/repair", "repair", inProject("project/repair"))
	serve("GET skills/withheld", "withheld")
	serve("GET skills/coverage", "coverage", inProject("project/coverage"))
	serve("GET credentials", "settings/credentials")
	serve("GET integrations/code-editors", "settings/code-editors")
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	o := s.opts
	s.mu.Unlock()

	// The React dev server is another origin. Only ever bound to loopback. A
	// forwarded answer carries Upstream's own CORS headers.
	cors := func() {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE")
	}
	if o.Upstream == nil {
		cors()
		if r.Method == http.MethodOptions {
			return
		}
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	name, ok := lookup(r)
	own := o.Page != "" && strings.HasPrefix(name, o.Page+"/")
	if path == "skills/open" && r.Method == http.MethodPost && o.Upstream == nil {
		io.WriteString(w, o.OpenError)
		return
	}
	if !ok && o.Upstream == nil {
		log.Printf("stub: no recording for %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
		return
	}
	get := r.Method == http.MethodGet
	if o.Delay > 0 && get && (own || name == "skills" || strings.HasPrefix(path, "skills/lock/")) {
		select {
		case <-time.After(o.Delay):
		case <-r.Context().Done():
			return
		}
	}
	if o.Fail && get && (own || name == "skills") || o.Broken != "" && o.Broken == path {
		cors()
		http.Error(w, `{"error":"stub failure","code":"INTERNAL"}`, http.StatusInternalServerError)
		return
	}
	if o.Upstream != nil {
		forward(o).ServeHTTP(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if o.Undetected && name == "availability" {
		name = "availability.undetected"
	}
	if o.Empty {
		switch name {
		case "skills", "usage":
			io.WriteString(w, "[]")
			return
		case "check-updates":
			io.WriteString(w, `{"results":[]}`)
			return
		case "lock-global":
			io.WriteString(w, `{"version":3,"skills":[],"lastSelectedAgents":null}`)
			return
		}
	}
	b, err := fixtures.ReadFile("fixtures/" + name + ".json")
	if o.Empty {
		if empty, e := fixtures.ReadFile("fixtures/" + name + ".empty.json"); e == nil {
			b, err = empty, nil
		}
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Write(b)
}

func forward(o Options) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(o.Upstream)
			p.Out.Header.Del("Accept-Encoding") // markOutdated reads the body
		},
		ModifyResponse: func(res *http.Response) error {
			if o.Outdated == "" || res.Request.Method != http.MethodGet ||
				res.Request.URL.Path != "/api/v1/skills/check-updates" {
				return nil
			}
			return markOutdated(res, o.Outdated)
		},
	}
}

func markOutdated(res *http.Response, name string) error {
	var body map[string]any
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return err
	}
	rows, _ := body["results"].([]any)
	for _, row := range rows {
		if r, ok := row.(map[string]any); ok && r["name"] == name {
			// The hashes an updatable row carries; the React badge reads them.
			r["status"], r["current"], r["available"] = "updateAvailable", strings.Repeat("0", 40), strings.Repeat("1", 40)
			delete(r, "reason")
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	res.Body.Close()
	res.Body = io.NopCloser(bytes.NewReader(b))
	res.ContentLength = int64(len(b))
	res.Header.Set("Content-Length", strconv.Itoa(len(b)))
	return nil
}
