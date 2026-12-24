package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func serve(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c := New(server.URL + "/api/v1")
	c.retryDelay = time.Millisecond
	return c
}

func TestAnsweredFailure(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(422)
		w.Write([]byte(`{"error":"no","code":"UNSUPPORTED_OPERATION","rejected_targets":[{"agent":"a","reason":"r","kind":"shared","readers":[{"agent":"b","managed":false}]}]}`))
	})
	_, err := c.ListAgents(context.Background())
	if err.Error() != "no" || ErrorCode(err) != "UNSUPPORTED_OPERATION" || !IsStatus(err, 422) {
		t.Fatal(err, ErrorCode(err))
	}
	if got := ErrorBodyOf(err).RejectedTargets; len(got) != 1 || got[0].Readers[0].Agent != "b" {
		t.Fatal(got)
	}
}

// ky's rule: idempotent methods get two more tries, a POST none.
func TestRetries(t *testing.T) {
	tries := map[string]int{}
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		tries[r.Method]++
		if r.Method == "GET" && tries["GET"] == 3 {
			w.Write([]byte("[]"))
			return
		}
		w.WriteHeader(502)
	})
	ctx := context.Background()
	if _, err := c.ListAgents(ctx); err != nil {
		t.Fatal(err)
	}
	c.InstallSkill(ctx, InstallSkillRequest{})
	err := c.DeleteCredential(ctx, "x")
	if tries["GET"] != 3 || tries["POST"] != 1 || tries["DELETE"] != 3 || !IsStatus(err, 502) {
		t.Fatal(tries, err)
	}
}

func TestTimeoutIsNotAFailureToRetry(t *testing.T) {
	var tries atomic.Int32
	release := make(chan struct{})
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		tries.Add(1)
		<-release
	})
	defer close(release)
	err := c.call(context.Background(), request{method: "GET", path: "x", timeout: 20 * time.Millisecond}, nil)
	var timedOut *TimeoutError
	if !errors.As(err, &timedOut) || tries.Load() != 1 {
		t.Fatal(err, tries.Load())
	}
}

func TestRefusedConnection(t *testing.T) {
	c := New("http://127.0.0.1:1/api/v1")
	c.retryDelay = time.Millisecond
	_, err := c.ListAgents(context.Background())
	var network *NetworkError
	if !errors.As(err, &network) || !Unreachable(err) {
		t.Fatal(err)
	}
}

func TestBodies(t *testing.T) {
	var none *string
	for _, c := range []struct {
		body any
		want string
	}{
		// null clears a provider's preset, a missing member leaves it.
		{UpdateInferenceProviderRequest{Preset: &none}, `{"latin_name":null,"display_name":null,"format":null,"api_base_url":null,"preset":null,"api_key":null,"models":null}`},
		{SetDisabledAgentsRequest{}, `{"agents":[]}`},
		{map[string]string{"a": "<&>"}, `{"a":"<&>"}`},
	} {
		got, err := MarshalBody(c.body)
		if err != nil || string(got) != c.want {
			t.Errorf("got %s %v, want %s", got, err, c.want)
		}
	}
	if BulkApplyTimeout(2) != 180*time.Second || BulkApplyTimeout(256) != 900*time.Second {
		t.Error("bulk budget")
	}
}

func TestBothShapesOfUpdates(t *testing.T) {
	for _, body := range []string{`[{"name":"a","scope":"global","status":"upToDate"}]`, `{"results":[{"name":"a","scope":"global","status":"upToDate"}]}`} {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) })
		got, err := c.CheckSkillUpdates(context.Background(), "", "", false, "")
		if err != nil || len(got) != 1 || got[0].Name != "a" {
			t.Fatal(got, err)
		}
	}
}

func TestBulkUninstallNamesEveryFailure(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(b), `"b"`) || strings.Contains(string(b), `"local"`) {
			w.WriteHeader(422)
			io.WriteString(w, `{"error":"no"}`)
			return
		}
		io.WriteString(w, "{}")
	})
	scopes := func(names ...string) (out []CCPluginScopeResponse) {
		for _, n := range names {
			out = append(out, CCPluginScopeResponse{Scope: n})
		}
		return out
	}
	plugins := []CCPluginResponse{{ID: "a", Scopes: scopes("user", "local", "local")}, {ID: "b", Scopes: scopes("user")}}
	if err := c.UninstallPlugins(t.Context(), plugins); err == nil || err.Error() != "a (local): no; b (user): no" {
		t.Error(err)
	}
	if err := c.UninstallPlugins(t.Context(), []CCPluginResponse{{ID: "a", Scopes: scopes("user")}}); err != nil {
		t.Error(err)
	}
}

func TestReinstallDoesNotInstallAfterAFailedUninstall(t *testing.T) {
	var paths []string
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.WriteHeader(422)
	})
	if _, err := c.ReinstallPlugin(t.Context(), "a", "user", true); err == nil || len(paths) != 1 {
		t.Error(err, paths)
	}
}

func TestNamedRepairsJoinTheirReports(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		var body RepairRequest
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			t.Error(err)
		}
		if body.Name == "bad" {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"dry_run":true,"scope":"global","skills":[{"name":%q}],"refused":%v}`, body.Name, body.Name == "a")
	})
	body := RepairRequest{Scope: "global", DryRun: true}
	got, err := c.RepairSkillsNamed(t.Context(), body, []string{"a", "b"})
	if err != nil || !got.DryRun || got.Scope != "global" || !got.Refused || len(got.Skills) != 2 || got.Skills[0].Name != "a" || got.Skills[1].Name != "b" {
		t.Errorf("%+v %v", got, err)
	}
	if got, err := c.RepairSkillsNamed(t.Context(), body, []string{}); err != nil || got.Refused || len(got.Skills) != 0 {
		t.Errorf("nothing chosen must repair nothing: %+v %v", got, err)
	}
	if got, err := c.RepairSkillsNamed(t.Context(), body, []string{"a", "bad", "b"}); !IsStatus(err, 500) || got.Skills != nil {
		t.Errorf("%+v %v", got, err)
	}
}
