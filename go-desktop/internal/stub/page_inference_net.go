package stub

import (
	"bytes"
	"io"
	"net/http"
	"strings"
)

// InferenceAgents answers the agent list and availability with OpenCode in
// them, which the built-in recordings leave out. It is a transport and not a
// recording of the page, so that a Delay does not hold the agents back.
func InferenceAgents(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return roundTrip(func(r *http.Request) (*http.Response, error) {
		var name string
		switch path := r.URL.Path; {
		case strings.HasSuffix(path, "/api/v1/agents"):
			name = "agents"
		case strings.HasSuffix(path, "/api/v1/agents/availability"):
			name = "availability"
		}
		if name == "" || r.Method != http.MethodGet {
			return base.RoundTrip(r)
		}
		b, err := fixtures.ReadFile("fixtures/inference/" + name + ".json")
		if err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(b)),
			Request:    r,
		}, nil
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// InferenceFixture is a recording of the page, for a scene or a test that
// answers a request with a changed copy of it.
func InferenceFixture(name string) string {
	b, err := fixtures.ReadFile("fixtures/inference/" + name + ".json")
	if err != nil {
		panic(err)
	}
	return string(b)
}
