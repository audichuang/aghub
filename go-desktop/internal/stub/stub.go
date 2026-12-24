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
	"maps"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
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
	// Page is the page whose recordings win where two pages, or a page and the
	// built-in ones, record the same route.
	Page string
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

// pageRoutes holds what page_<page>.go files add, so that a page needs no edit
// here: its recordings are fixtures/<page>/<name>.json, and <name>.empty.json
// is what Options.Empty answers, where there is one. Each page has a mux of its
// own: in a shared one, two pages reading one route panic once both are merged.
var pageRoutes = map[string]*http.ServeMux{}

// recording is a fixture name, kept in a ServeMux as if it were a handler.
type recording string

func (recording) ServeHTTP(http.ResponseWriter, *http.Request) {}

// serve answers pattern, as "GET agents/{agent}/sub-agents", with the fixture
// of that name, whose directory is the page.
func serve(pattern, fixture string) {
	method, route, _ := strings.Cut(pattern, " ")
	page, _, _ := strings.Cut(fixture, "/")
	if pageRoutes[page] == nil {
		pageRoutes[page] = http.NewServeMux()
	}
	pageRoutes[page].Handle(method+" /api/v1/"+route, recording(fixture))
}

func pageRecording(page string, r *http.Request) (string, bool) {
	mux := pageRoutes[page]
	if mux == nil {
		return "", false
	}
	h, _ := mux.Handler(r)
	name, ok := h.(recording)
	return string(name), ok
}

// lookup names the recording answering r: the page's own, else the built-in
// one, else another page's. own reports the first.
func lookup(page, path string, r *http.Request) (name string, own, ok bool) {
	if name, ok = pageRecording(page, r); ok {
		return name, true, true
	}
	if name, ok = routes[path]; ok {
		return name, false, true
	}
	for _, other := range slices.Sorted(maps.Keys(pageRoutes)) {
		if name, ok = pageRecording(other, r); ok {
			return name, false, true
		}
	}
	return "", false, false
}

var routes = map[string]string{
	"agents":                    "agents",
	"agents/availability":       "availability",
	"agents/disabled":           "disabled",
	"agents/all/skills":         "skills",
	"skills/lock/global":        "lock-global",
	"skills/lock/project":       "lock-project",
	"skills/check-updates":      "check-updates",
	"skills/usage":              "usage",
	"skills/content":            "content",
	"skills/tree":               "tree",
	"skills/sources":            "sources",
	"skills/repair":             "repair",
	"skills/withheld":           "withheld",
	"skills/coverage":           "none",
	"credentials":               "none",
	"integrations/code-editors": "none",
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
	name, own, ok := lookup(o.Page, path, r)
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
	if o.Delay > 0 && get && (own || name == "skills" || strings.HasPrefix(name, "lock-")) {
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
