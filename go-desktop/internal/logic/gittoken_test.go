package logic

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

func TestForwardForCheck(t *testing.T) {
	lists := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !lists {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/skills/sources" || r.URL.RawQuery != "project_root=%2Fp&scope=project" {
			t.Errorf("listed by %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"sources":[{"source":"o/r","sourceUrl":"https://git.example/o/r","sourceType":"git"},{"source":"/here","sourceType":"local"},{"source":"o/public","sourceType":"github"}]}`))
	}))
	defer server.Close()
	c := api.New(server.URL)
	check := func() (string, error) { return ForwardForCheck(t.Context(), c, "project", "/p") }

	if got, err := check(); got != "" || err != nil {
		t.Errorf("a server that takes none is sent %q, %v", got, err)
	}
	var asked []string
	c.GitTokens = GitTokens(func(source string) (*ForwardedToken, error) {
		asked = append(asked, source)
		if source == "o/public" {
			return nil, nil
		}
		return &ForwardedToken{Token: "T"}, nil
	})
	want, _ := EncodeGitTokens(map[string]ForwardedToken{"https://git.example/o/r": {Token: "T"}})
	if got, err := check(); got != want || err != nil || len(asked) != 2 {
		t.Errorf("sent %q, %v, asking for %q", got, err, asked)
	}
	// Without the list the check still runs.
	lists = false
	if got, err := check(); got != "" || err != nil {
		t.Errorf("sent %q, %v", got, err)
	}
}

func TestForwardForSource(t *testing.T) {
	c := api.New("http://127.0.0.1:1")
	c.GitTokens = GitTokens(func(string) (*ForwardedToken, error) { return nil, errors.New("locked") })
	if _, err := ForwardForSource(c, "o/r"); err == nil {
		t.Error("the failure is lost")
	}
	if got, err := ForwardForSource(c, ""); got != "" || err != nil {
		t.Errorf("no source sends %q, %v", got, err)
	}
}
