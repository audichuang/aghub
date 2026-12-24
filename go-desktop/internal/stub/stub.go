// Package stub serves recorded aghub-api answers, written from the Rust DTOs in
// crates/api, for UI work on a machine where aghub-api is not built.
package stub

import (
	"embed"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

//go:embed fixtures
var fixtures embed.FS

// Options selects the state the stub puts the UI in.
type Options struct {
	Empty bool          // no skill is installed
	Fail  bool          // the skill list answers 500
	Delay time.Duration // held back: the skill list and the locks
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
	// The React dev server is another origin. Only ever bound to loopback.
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE")
	if r.Method == http.MethodOptions {
		return
	}
	s.mu.Lock()
	o := s.opts
	s.mu.Unlock()

	path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	name, ok := routes[path]
	if !ok {
		log.Printf("stub: no recording for %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
		return
	}
	if o.Delay > 0 && (name == "skills" || strings.HasPrefix(name, "lock-")) {
		select {
		case <-time.After(o.Delay):
		case <-r.Context().Done():
			return
		}
	}
	if o.Fail && name == "skills" {
		http.Error(w, `{"error":"stub failure","code":"INTERNAL"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if o.Empty {
		switch name {
		case "skills", "check-updates", "usage":
			io.WriteString(w, "[]")
			return
		case "lock-global":
			io.WriteString(w, `{"version":3,"skills":[],"lastSelectedAgents":null}`)
			return
		}
	}
	b, err := fixtures.ReadFile("fixtures/" + name + ".json")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Write(b)
}
