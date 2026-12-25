// Package api is the Go port of the Rust HTTP API (crates/api): JSON under
// /api/v1, for the desktop app, on the loopback interface only.
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/keyring"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// Config is what a server serves with. The zero value is the real thing.
type Config struct {
	// AppDataDir is where the inference providers live, "" = paths.AppDataDir().
	// The agent selection is always read from the shared root, as in Rust.
	AppDataDir string
	Log        io.Writer // request lines and warnings, nil = none
	// Keyring opens the credential store, nil = the OS one.
	Keyring func() (keyring.Keyring, error)
	// MarketBaseURL is the skills registry, "" = https://skills.sh/api/.
	MarketBaseURL string
}

type server struct {
	cfg   Config
	log   output.Log
	creds *credentialStore
	// gate serializes the mutations; reads never take it.
	gate chan struct{}
	wait time.Duration // for the gate
}

// Handler serves the API.
func Handler(cfg Config) http.Handler { return newServer(cfg) }

func newServer(cfg Config) *server {
	if cfg.AppDataDir == "" {
		cfg.AppDataDir = paths.AppDataDir()
	}
	if cfg.Keyring == nil {
		cfg.Keyring = keyring.Open
	}
	if cfg.MarketBaseURL == "" {
		cfg.MarketBaseURL = "https://skills.sh/api/"
	}
	return &server{
		cfg:   cfg,
		log:   output.Log{W: cfg.Log},
		creds: &credentialStore{open: cfg.Keyring, log: output.Log{W: cfg.Log}},
		gate:  make(chan struct{}, 1),
		wait:  lock.DefaultTimeout,
	}
}

// bodyLimit is Rocket's default limit on a JSON body.
const bodyLimit = 1 << 20

// handler answers one request with a value to write as JSON (or one of the
// reply types below), or an error (see errorReply).
type handler func(*request) (any, error)

type (
	created   struct{ v any } // 201
	noContent struct{}        // 204
	plainText string          // 200 text/plain; "" is an empty body
)

// recorder remembers the status for the request line.
type recorder struct {
	http.ResponseWriter
	status int
}

func (w *recorder) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// ServeHTTP logs the method, path and status only: the headers carry git
// tokens (X-Aghub-Git-Tokens) and a query can name a source with one.
func (s *server) ServeHTTP(out http.ResponseWriter, r *http.Request) {
	w := &recorder{ResponseWriter: out, status: http.StatusOK}
	defer func() {
		if cause := recover(); cause != nil {
			// Not the panic value: it may quote the request.
			s.logf("panic serving %s %s\n%s", r.Method, r.URL.EscapedPath(), debug.Stack())
			writeStatus(w, http.StatusInternalServerError)
		}
		s.logf("%s %s -> %d", r.Method, r.URL.EscapedPath(), w.status)
	}()
	if !admit(w, r) {
		return
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Permissions-Policy", "interest-cohort=()")
	if !s.cors(w, r) {
		return
	}
	s.serve(w, r)
}

func (s *server) logf(format string, args ...any) {
	if s.cfg.Log != nil {
		fmt.Fprintf(s.cfg.Log, format+"\n", args...)
	}
}

// admit answers what the Rust server's HTTP library and Rocket refuse before
// any route, guard or header: URI characters hyper does not take and methods
// Rocket does not know. It also drops a fragment, as hyper does.
func admit(w http.ResponseWriter, r *http.Request) bool {
	uri, _, fragment := strings.Cut(r.RequestURI, "#")
	path, query, _ := strings.Cut(uri, "?")
	bad := strings.ContainsAny(path, "<>`") || strings.ContainsAny(query, `"<>`)
	if fragment && !bad {
		u, err := url.ParseRequestURI(uri)
		if bad = err != nil; !bad {
			r.RequestURI, r.URL = uri, u
		}
	}
	if !strings.HasPrefix(r.RequestURI, "/") && r.URL.IsAbs() {
		r.RequestURI = r.URL.RequestURI() // Rocket never sees the authority
	}
	switch {
	case bad:
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusBadRequest)
	case !slices.Contains(knownMethods, r.Method), r.Method == http.MethodConnect:
		writeStatus(w, http.StatusBadRequest)
	default:
		return true
	}
	return false
}

// segments splits the path as Rocket does: empty segments do not count.
func segments(r *http.Request) []string {
	var out []string
	for part := range strings.SplitSeq(r.URL.EscapedPath(), "/") {
		if part != "" {
			out = append(out, strings.ToValidUTF8(unescape(part), "\uFFFD"))
		}
	}
	return out
}

func underAPI(segments []string) ([]string, bool) {
	if len(segments) < 2 || segments[0] != "api" || segments[1] != "v1" {
		return nil, false
	}
	return segments[2:], true
}

// serve is the one place a route is reached from, so no route can miss the
// trusted-origin guard.
func (s *server) serve(w http.ResponseWriter, r *http.Request) {
	method := r.Method
	if method == http.MethodHead {
		method = http.MethodGet
	}
	rest, ok := underAPI(segments(r))
	found, params, routed := match(method, rest)
	if !ok || !routed || found.json && !isJSON(r.Header.Get("Content-Type")) {
		writeJSON(w, http.StatusNotFound, errorBody{
			Error: "Route '" + r.RequestURI + "' not found", Code: "NOT_FOUND"})
		return
	}
	if !trustedCaller(r) {
		writeStatus(w, http.StatusForbidden)
		return
	}
	req := &request{Request: r, server: s, params: params, query: parseQuery(r.URL.RawQuery)}
	if name, ok := params["agent"]; ok {
		if err := req.parseAgent(name); err != nil {
			writeStatus(w, http.StatusUnprocessableEntity)
			return
		}
	}
	bound, ok := handlers[found]
	if !ok {
		writeJSON(w, http.StatusNotImplemented, errorBody{
			Error: found.method + " " + found.pattern + " is not implemented in the Go build yet",
			Code:  "NOT_IMPLEMENTED"})
		return
	}
	if method != http.MethodGet {
		// Read before the gate, so a slow upload holds up nobody else.
		req.body, req.bodyErr = io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit))
	}
	if bound.gated {
		release, err := req.lockGate()
		if err != nil {
			writeError(w, err)
			return
		}
		defer release()
	}
	reply, err := bound.serve(req)
	if err != nil {
		writeError(w, err)
		return
	}
	switch v := reply.(type) {
	case created:
		writeJSON(w, http.StatusCreated, v.v)
	case noContent:
		w.WriteHeader(http.StatusNoContent)
	case plainText:
		if v != "" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(v)))
		io.WriteString(w, string(v))
	default:
		writeJSON(w, http.StatusOK, v)
	}
}

// lockGate waits for the other mutations as long as a mutation waits for
// another process, then reports the same busy conflict.
func (r *request) lockGate() (release func(), err error) {
	timer := time.NewTimer(r.server.wait)
	defer timer.Stop()
	select {
	case r.server.gate <- struct{}{}:
		return func() { <-r.server.gate }, nil
	case <-r.Context().Done():
		return nil, r.Context().Err()
	case <-timer.C:
		return nil, errBusy
	}
}

// isJSON reports whether Rocket reads contentType as application/json: its
// media type grammar takes the whole value or nothing, so "application/json;"
// is no content type at all.
func isJSON(contentType string) bool {
	top, rest, _ := strings.Cut(contentType, "/")
	sub := token(rest)
	if !strings.EqualFold(top, "application") || !strings.EqualFold(sub, "json") {
		return false
	}
	for rest = rest[len(sub):]; rest != ""; rest = strings.TrimLeft(rest, " \t") {
		param, ok := strings.CutPrefix(rest, ";")
		if !ok {
			return false
		}
		param = strings.TrimLeft(param, " \t")
		key := token(param)
		value, ok := strings.CutPrefix(param[len(key):], "=")
		if key == "" || !ok {
			return false
		}
		if quoted, ok := strings.CutPrefix(value, `"`); ok {
			end := 0
			for ; end < len(quoted) && quoted[end] != '"'; end++ {
				if quoted[end] == '\\' {
					end++
				}
			}
			if end >= len(quoted) {
				return false
			}
			rest = quoted[end+1:]
		} else if word := token(value); word != "" {
			rest = value[len(word):]
		} else {
			return false
		}
	}
	return true
}

// token is the leading run of RFC 7230 token characters of s.
func token(s string) string {
	end := strings.IndexFunc(s, func(c rune) bool {
		return !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= '^' && c <= '~' ||
			c >= '#' && c <= '\'' || strings.ContainsRune("!*+-.", c))
	})
	if end < 0 {
		return s
	}
	return s[:end]
}

// encode is serde_json::to_string.
func encode(v any) ([]byte, error) {
	pretty, err := output.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Compact(&out, pretty); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	text, err := encode(v)
	if err != nil {
		writeStatus(w, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(text)))
	w.WriteHeader(status)
	w.Write(text)
}

// errBadUTF8 is Rocket failing to read a body as a string.
var errBadUTF8 = errors.New("stream did not contain valid UTF-8")

func validUTF8(body []byte) error {
	if !utf8.Valid(body) {
		return errBadUTF8
	}
	return nil
}
