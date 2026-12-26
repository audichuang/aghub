package stub

import (
	"bytes"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// SubagentsRule is what SubagentsNet does with the requests of one method whose
// path and query contain Path, and whose body contains Sent: hold them until
// Release, answer them itself with Status and Body, or both. With neither, they
// go on as they were.
type SubagentsRule struct {
	Method, Path, Sent string
	Status             int
	Body               string
	Hold               bool
}

// SubagentsNet is a transport in front of the stub for the states its
// recordings cannot make: a write held or refused, a project that holds
// something else than the global scope. It keeps what was written.
type SubagentsNet struct {
	Base http.RoundTripper

	mu      sync.Mutex
	rules   []SubagentsRule
	writes  []string
	release chan struct{}
}

// NewSubagentsNet returns a transport over base, http.DefaultTransport when nil.
func NewSubagentsNet(base http.RoundTripper, rules ...SubagentsRule) *SubagentsNet {
	if base == nil {
		base = http.DefaultTransport
	}
	return &SubagentsNet{Base: base, rules: rules, release: make(chan struct{})}
}

// Set replaces the rules.
func (n *SubagentsNet) Set(rules ...SubagentsRule) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.rules = rules
}

// Release lets the held requests go on.
func (n *SubagentsNet) Release() {
	n.mu.Lock()
	defer n.mu.Unlock()
	close(n.release)
	n.release = make(chan struct{})
}

// Writes are the requests other than GET so far, as
// "PUT /agents/claude/sub-agents/x?scope=global {body}", sorted: those of one
// action are sent at once.
func (n *SubagentsNet) Writes() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Sorted(slices.Values(n.writes))
}

func (n *SubagentsNet) RoundTrip(r *http.Request) (*http.Response, error) {
	uri := strings.TrimPrefix(r.URL.RequestURI(), "/api/v1")
	var body []byte
	if r.Body != nil {
		var err error
		body, err = io.ReadAll(r.Body)
		r.Body.Close()
		if err != nil {
			return nil, err
		}
		r = r.Clone(r.Context())
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	n.mu.Lock()
	if r.Method != http.MethodGet {
		n.writes = append(n.writes, strings.TrimSpace(r.Method+" "+uri+" "+string(body)))
	}
	var rule SubagentsRule
	for _, c := range n.rules {
		if c.Method == r.Method && strings.Contains(uri, c.Path) && strings.Contains(string(body), c.Sent) {
			rule = c
			break
		}
	}
	release := n.release
	n.mu.Unlock()
	if rule.Hold {
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	if rule.Status == 0 {
		return n.Base.RoundTrip(r)
	}
	return &http.Response{
		StatusCode: rule.Status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(rule.Body)),
		Request:    r,
	}, nil
}
