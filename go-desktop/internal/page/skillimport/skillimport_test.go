package skillimport_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

type call struct {
	method, path, query, forwarded string
	body                           map[string]any
}

// recorder stands behind the stub, notes every request that writes or scans,
// and lets a test answer in its place.
type recorder struct {
	mu     sync.Mutex
	calls  []call
	answer func(call) (status int, body string, ok bool)
}

// open shows view over the recordings. view is made once, as a panel is.
func open(t *testing.T, o stub.Options, view func(*page.Env), answer func(call) (int, string, bool)) (pagetest.Page, *recorder) {
	t.Helper()
	rec := &recorder{answer: answer}
	o.Page = "skillimport"
	// Delay here holds the source diff for ever, to show the check running.
	hold := o.Delay > 0
	o.Delay = 0
	recorded := stub.New(o)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		c := call{method: r.Method, path: strings.TrimPrefix(r.URL.Path, "/api/v1/"), query: r.URL.RawQuery, forwarded: r.Header.Get("X-Aghub-Git-Tokens")}
		_ = json.Unmarshal(raw, &c.body)
		if r.Method != http.MethodOptions {
			rec.mu.Lock()
			rec.calls = append(rec.calls, c)
			answer := rec.answer
			rec.mu.Unlock()
			if answer != nil {
				if status, body, ok := answer(c); ok {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					io.WriteString(w, body)
					return
				}
			}
		}
		if hold && c.path == "skills/sources/diff" && r.Method == http.MethodGet {
			<-r.Context().Done()
			return
		}
		recorded.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
	})
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	outer := stub.Options{Upstream: address}
	if hold {
		// Tells pagetest not to wait; the page name keeps the outer stub from
		// holding back the agents too.
		outer.Delay, outer.Page = time.Hour, "none"
	}
	p := pagetest.Open(t, "/", func(e *page.Env, _ *ui.Route) {
		// As on a remote that takes tokens, which here are the sources they are of.
		e.API.GitTokens = func(sources []string) (string, error) { return strings.Join(sources, " "), nil }
		view(e)
	}, outer, nil)
	t.Cleanup(rec.forwarded(t))
	// Tall enough that no panel has to be scrolled to reach a button.
	p.Resize(1200, 2000)
	return p, rec
}

// forwarded is the check that every request which reads a source carried the
// token of that source.
func (r *recorder) forwarded(t *testing.T) func() {
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, c := range r.calls {
			var want any
			switch c.path {
			case "skills/git/scan":
				want = c.body["url"]
			case "skills/apply-updates":
				want = c.body["source"]
			case "skills/sources/diff":
				q, _ := url.ParseQuery(c.query)
				want = q.Get("source")
			case "skills/apply-update", "skills/accept-rename":
				want = repoURL
			case "skills/check-updates":
				want = "https://github.com/anthropics/skills.git https://github.com/audichuang/aghub.git" // of the recorded sources
			default:
				continue
			}
			if c.forwarded != want {
				t.Errorf("%s %s went with the token of %q, not of %q", c.method, c.path, c.forwarded, want)
			}
		}
	}
}

// sent returns the requests of method to path, the oldest first.
func (r *recorder) sent(method, path string) []call {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []call
	for _, c := range r.calls {
		if c.method == method && c.path == path {
			out = append(out, c)
		}
	}
	return out
}

// wait advances the window until done, for what no query tracks.
func wait(t *testing.T, p pagetest.Page, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		p.Advance(50 * time.Millisecond)
		if done() {
			p.Settle(t)
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("waiting for %s: %q", what, p.Texts())
}

func click(t *testing.T, p pagetest.Page, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if err := p.Click(label); err != nil {
			t.Fatalf("click %q: %v: %q", label, err, p.Texts())
		}
		p.Settle(t)
	}
}

// press clicks the element of role and name, where a label shares the name.
func press(t *testing.T, p pagetest.Page, role ui.AccessRole, name string) {
	t.Helper()
	pressNth(t, p, role, name, 0)
}

// pressNth clicks the n'th element of role and name, from 0.
func pressNth(t *testing.T, p pagetest.Page, role ui.AccessRole, name string, n int) {
	t.Helper()
	for _, info := range p.AccessAll() {
		if info.Role != role || info.Name != name {
			continue
		}
		if n == 0 {
			p.ClickAt(info.Bounds.Center())
			p.Settle(t)
			return
		}
		n--
	}
	t.Fatalf("no such %q: %q", name, p.Texts())
}

func fill(t *testing.T, p pagetest.Page, label, text string) {
	t.Helper()
	click(t, p, label)
	p.Type(text)
	p.Settle(t)
}

// shows fails unless every text is somewhere on screen.
func shows(t *testing.T, p pagetest.Page, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if !p.HasText(text) {
			t.Errorf("missing %q: %q", text, p.Texts())
		}
	}
}

func hides(t *testing.T, p pagetest.Page, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if p.HasText(text) {
			t.Errorf("unexpected %q: %q", text, p.Texts())
		}
	}
}

// body is the JSON of a request, for one comparison of the whole of it.
func body(c call) string {
	b, _ := json.Marshal(c.body)
	return string(b)
}

func same(t *testing.T, got, want string) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(got), &a)
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	if string(x) != string(y) {
		t.Errorf("sent %s, want %s", x, y)
	}
}

func count(list []string, v string) (n int) {
	return len(slices.DeleteFunc(slices.Clone(list), func(x string) bool { return x != v }))
}
