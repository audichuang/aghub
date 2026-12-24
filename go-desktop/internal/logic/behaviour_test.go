package logic

// What gen/logic.mjs cannot record: calls that take functions or clients, and
// rules that live inside a React hook or component.

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

func words(key string, values map[string]string) string {
	out := key
	for _, k := range slices.Sorted(maps.Keys(values)) {
		out += "|" + values[k]
	}
	return out
}

type fakeClient struct {
	byName api.DeleteSkillByNameResponse
	byPath api.DeleteSkillByPathResponse
	err    error
	reads  map[string]error
	sent   any
}

func (f *fakeClient) GetSkill(_ context.Context, agent, _, _, _ string) (api.SkillResponse, error) {
	if err, ok := f.reads[agent]; ok {
		return api.SkillResponse{}, err
	}
	return api.SkillResponse{}, &api.HTTPError{Status: 404}
}

func (f *fakeClient) DeleteSkill(context.Context, string, string, string, string, bool, []string) (api.DeleteSkillByPathResponse, error) {
	return f.byPath, f.err
}

func (f *fakeClient) DeleteSkillByPath(_ context.Context, body api.DeleteSkillByPathRequest) (api.DeleteSkillByPathResponse, error) {
	f.sent = body
	return f.byPath, f.err
}

func (f *fakeClient) DeleteSkillByName(_ context.Context, body api.DeleteSkillByNameRequest) (api.DeleteSkillByNameResponse, error) {
	f.sent = body
	return f.byName, f.err
}

func refused(targets ...api.RejectedTarget) error {
	return &api.HTTPError{Status: 422, Body: &api.ErrorBody{Code: "UNSUPPORTED_OPERATION", Error: "nothing was written", RejectedTargets: targets}}
}

func TestDeleteAcrossScopes(t *testing.T) {
	root := "/p"
	row := func(scope, outcome, failure string) api.DeleteSkillScopeResult {
		r := api.DeleteSkillScopeResult{Scope: scope, Outcome: api.RemovalOutcomeKind(outcome)}
		if failure != "" {
			r.Error = &failure
		}
		return r
	}
	answer := func(outcome string, rows ...api.DeleteSkillScopeResult) api.DeleteSkillByNameResponse {
		return api.DeleteSkillByNameResponse{Outcome: api.RemovalOutcomeKind(outcome), Scopes: rows}
	}
	for _, c := range []struct {
		name             string
		client           fakeClient
		context          string
		verdict, message string
	}{
		{"removed", fakeClient{byName: answer("removed", row("global", "removed", ""))}, "", "removed", ""},
		{"absent", fakeClient{byName: answer("absent", row("global", "absent", ""))}, "", "absent", ""},
		{
			"later scope failed", fakeClient{byName: answer("partial", row("global", "removed", ""), row("project", "failed", "boom"))},
			"", "partial", "deleteSkillCrossScopePartial|scopeProject|boom|scopeGlobal",
		},
		{"kept", fakeClient{byName: answer("kept", row("global", "kept", ""))}, "", "refused", "deleteSkillKeptSharedMaster|s"},
		{"kept in bulk", fakeClient{byName: answer("kept", row("global", "kept", ""))}, "bulk", "refused", "bulkDeleteKept"},
		{
			"preflight", fakeClient{err: refused(api.RejectedTarget{Agent: "codex", Reason: "no project config"})},
			"", "refused", "no project config",
		},
		{
			"git", fakeClient{err: refused(api.RejectedTarget{Agent: "claude", Kind: "git", Path: "/g", Reason: "r"})},
			"", "refused", "deleteSkillKeptGit|s|/g",
		},
	} {
		changed := 0
		got, err := DeleteSkill(t.Context(), &c.client, DeleteSkillOptions{
			Name: "s", Intent: DeleteIntent{Kind: "all-agents"}, Context: c.context, Text: words,
			Scopes: []ScopeTarget{
				{Scope: "global", Agents: []string{"claude"}},
				{Scope: "project", ProjectRoot: &root, Agents: []string{"codex"}},
			},
			Invalidate: func() { changed++ },
		})
		if err != nil || got.Verdict != c.verdict || got.Message != c.message || changed != 1 {
			t.Errorf("%s: %+v, %v (invalidated %d)", c.name, got, err, changed)
		}
		body := c.client.sent.(api.DeleteSkillByNameRequest)
		if !*body.Confirm || len(body.Scopes) != 2 || body.Scopes[0].ProjectRoot != nil || *body.Scopes[1].ProjectRoot != "/p" {
			t.Errorf("%s: sent %+v", c.name, body)
		}
	}
}

func TestTimedOutDeleteIsDecidedByReads(t *testing.T) {
	timeout := &api.TimeoutError{Method: "DELETE", URL: "u"}
	for name, c := range map[string]struct {
		reads  map[string]error
		agents []string
		want   string
	}{
		"gone":            {nil, []string{"claude"}, "removed"},
		"still readable":  {map[string]error{"claude": nil}, []string{"claude"}, "refused"},
		"one read failed": {map[string]error{"codex": &api.HTTPError{Status: 500}}, []string{"claude", "codex"}, "refused"},
		"no agent named":  {nil, nil, "refused"},
	} {
		got, err := DeleteSkill(t.Context(), &fakeClient{err: timeout, reads: c.reads}, DeleteSkillOptions{
			Name: "s", Agent: "claude", Text: words, Intent: DeleteIntent{Kind: "from-agents", Agents: c.agents},
		})
		if err != nil || got.Verdict != c.want {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}

func TestDeleteByPathAndGuards(t *testing.T) {
	client := &fakeClient{byPath: api.DeleteSkillByPathResponse{Outcome: "removed", StillReadByUnmanaged: []string{"cursor"}}}
	got, err := DeleteSkill(t.Context(), client, DeleteSkillOptions{
		Name: "s", Text: words,
		Intent: DeleteIntent{Kind: "by-path", SourcePath: "/x", Agents: []string{"claude"}},
	})
	if err != nil || !got.Success || !got.UnmanagedKept {
		t.Fatalf("%+v, %v", got, err)
	}
	if body := client.sent.(api.DeleteSkillByPathRequest); body.Scope != "global" || body.ProjectRoot != nil || !*body.Confirm {
		t.Errorf("sent %+v", body)
	}
	if _, err := DeleteSkill(t.Context(), client, DeleteSkillOptions{Name: "s", Text: words, Intent: DeleteIntent{Kind: "all-agents"}}); err == nil {
		t.Error("a by-name delete without an agent must not be sent")
	}
}

func TestSharedReadersOfferARetry(t *testing.T) {
	shared := api.RejectedTarget{Kind: "shared", Reason: "r", Readers: []api.RejectedTargetReader{{Managed: false}}}
	if r := InterpretRefusal(refused(shared), false, "s", words); !r.RetryWithUnmanaged {
		t.Errorf("only unmanaged readers: %+v", r)
	}
	if r := InterpretRefusal(refused(shared), true, "s", words); r.RetryWithUnmanaged || r.Message != "r" {
		t.Errorf("already consented: %+v", r)
	}
	shared.Readers = []api.RejectedTargetReader{{Managed: true}}
	if r := InterpretRefusal(refused(shared), false, "s", words); r.RetryWithUnmanaged {
		t.Errorf("a managed reader: %+v", r)
	}
}

func TestHoldersMergeScopesAndSkipMcp(t *testing.T) {
	var asked []string
	read := func(_ context.Context, name, scope, root string) (api.SkillHoldersResponse, error) {
		asked = append(asked, name+" "+scope+" "+root)
		return api.SkillHoldersResponse{Managed: []string{scope}}, nil
	}
	got, err := FetchBulkHolders(t.Context(), read, []DeleteGroup{
		{Key: "a", ResourceType: "skill", Items: []DeleteItem{{Name: "a", Source: "global"}, {Name: "a", Source: "project"}}},
		{Key: "m", ResourceType: "mcp", Items: []DeleteItem{{Name: "m"}}},
	}, "mixed", "/p")
	if err != nil || !slices.Equal(got.Managed, []string{"global", "project"}) || len(got.ByGroup) != 1 {
		t.Fatalf("%+v, %v", got, err)
	}
	if want := []string{"a global ", "a project /p"}; !slices.Equal(asked, want) {
		t.Errorf("asked %q", asked)
	}
}

func TestRequestFailure(t *testing.T) {
	for _, c := range []struct {
		err      error
		definite bool
		text     string
	}{
		{&api.HTTPError{Status: 409, Body: &api.ErrorBody{Error: "locked"}}, true, "locked"},
		{&api.HTTPError{Status: 500, Body: &api.ErrorBody{Error: "boom"}}, false, "boom"},
		{&api.TimeoutError{Method: "POST", URL: "http://127.0.0.1:1/x"}, false, ""},
		{errors.New("socket"), false, ""},
	} {
		if definite, text := DescribeRequestFailure(c.err); definite != c.definite || text != c.text {
			t.Errorf("%v: %v %q", c.err, definite, text)
		}
	}
}

func TestSendingInBatchesStopsAtAFailure(t *testing.T) {
	names := make([]string, api.MaxBatchNames+1)
	calls, chunks := 0, 0
	got, err := SendInBatches(names, func(c []string) ([]string, error) {
		if calls++; calls == 2 {
			return nil, errors.New("no")
		}
		return c, nil
	}, func([]string) { chunks++ })
	if err == nil || len(got) != api.MaxBatchNames || chunks != 1 {
		t.Errorf("%d results, %d chunks, %v", len(got), chunks, err)
	}
}

func TestApplyAllStopsAtAFailedSource(t *testing.T) {
	batches := []SourceUpdateBatch{
		{Names: []string{"a"}},
		{Names: []string{"b"}},
		{Names: []string{"c"}},
	}
	calls := 0
	got, ok := ApplyAll(t.Context(), batches, func(context.Context, api.ApplySkillUpdatesRequest) (api.ApplySkillUpdatesResponse, error) {
		if calls++; calls == 2 {
			return api.ApplySkillUpdatesResponse{}, &api.TimeoutError{}
		}
		return api.ApplySkillUpdatesResponse{Results: []api.ApplySkillUpdateResponse{{Name: "a", Success: true}}}, nil
	})
	if !ok || calls != 2 || got.Updated != 1 || !got.Unconfirmed {
		t.Errorf("%+v ok=%v calls=%d", got, ok, calls)
	}
	if _, ok := ApplyAll(t.Context(), nil, nil); ok {
		t.Error("nothing to apply")
	}
}

func TestWritePreferenceRollsBack(t *testing.T) {
	var shown, saved []int
	failure := errors.New("disk full")
	err := WritePreference(1, 2, func(v int) { shown = append(shown, v) }, func(v int) error {
		saved = append(saved, v)
		return failure
	})
	if !errors.Is(err, failure) || !slices.Equal(shown, []int{2, 1}) || !slices.Equal(saved, []int{2, 1}) {
		t.Errorf("%v shown %v saved %v", err, shown, saved)
	}
}

type hintStore map[string]string

func (h hintStore) GetItem(k string) (string, bool, error) { v, ok := h[k]; return v, ok, nil }
func (h hintStore) SetItem(k, v string) error              { h[k] = v; return nil }

func TestCredentialHintOncePerWeek(t *testing.T) {
	store, now := hintStore{}, time.UnixMilli(1_800_000_000_000)
	missing := []HintSource{{SourceType: "github", CredentialStatus: "missing"}}
	for _, c := range []struct {
		sources []HintSource
		after   time.Duration
		want    bool
	}{
		{[]HintSource{{SourceType: "git", CredentialStatus: "missing"}}, 0, false},
		{[]HintSource{{SourceType: "github"}}, 0, false},
		{missing, 0, true},
		{missing, 6 * 24 * time.Hour, false},
		{missing, 7 * 24 * time.Hour, true},
	} {
		if got := ClaimCredentialSpeedHint(c.sources, now.Add(c.after), store); got != c.want {
			t.Errorf("%v after %v: %v", c.sources, c.after, got)
		}
	}
}

func TestMultiSelect(t *testing.T) {
	list := []string{"a", "b", "c", "d"}
	click := func(m *MultiSelect, selected []string, key string, shift, meta, grouped bool) []string {
		// What a list box reports: its own keys with the clicked one toggled.
		own := filter(selected, func(k string) bool { return !grouped || slices.Contains(list, k) })
		reported := filter(own, func(k string) bool { return k != key })
		if len(reported) == len(own) {
			reported = append(reported, key)
		}
		next, _ := m.Click(selected, reported, list, shift, meta, grouped)
		return slices.Sorted(slices.Values(next))
	}
	var m MultiSelect
	for i, c := range []struct {
		selected             []string
		key                  string
		shift, meta, grouped bool
		want                 string
	}{
		{nil, "b", false, false, false, "b"},
		{[]string{"b"}, "d", true, false, false, "b c d"},
		{[]string{"b", "c", "d"}, "a", false, true, false, "a b c d"},
		{[]string{"a", "z"}, "c", false, false, true, "c"},
		{[]string{"c", "z"}, "d", false, true, true, "c d z"},
		{[]string{"z"}, "b", true, false, true, "b c d z"},
	} {
		if got := strings.Join(click(&m, c.selected, c.key, c.shift, c.meta, c.grouped), " "); got != c.want {
			t.Errorf("click %d: %q, want %q", i, got, c.want)
		}
	}
}

func TestSidebarPreferences(t *testing.T) {
	items := DefaultSidebarItems()
	moved := MoveSidebarItem(items, items[1].ID, "up")
	if moved[0].ID != items[1].ID || items[0].ID == moved[0].ID {
		t.Errorf("move: %+v", moved)
	}
	if got := MoveSidebarItem(items, items[0].ID, "up"); !reflect.DeepEqual(got, items) {
		t.Errorf("past the edge: %+v", got)
	}
	hidden := SetSidebarVisibility(items, items[0].ID, false)
	if hidden[0].Visible || !items[0].Visible {
		t.Error("visibility must change a copy")
	}
}

func TestMergeAvailability(t *testing.T) {
	got := MergeAvailability(
		[]api.AgentInfo{{ID: "a"}, {ID: "b"}, {ID: "c"}},
		[]api.AgentAvailabilityDto{{ID: "a", IsAvailable: true}, {ID: "b", IsAvailable: true}},
		[]string{"b"},
	)
	if !got[0].IsUsable || got[1].IsUsable || !got[1].IsDisabled || got[2].IsUsable || got[2].Availability.ID != "c" {
		t.Errorf("%+v", got)
	}
}

func TestSettleInstalls(t *testing.T) {
	agents := []api.AgentInfo{{ID: "claude", DisplayName: "Claude"}}
	pending := PendingInstalls([]string{"claude", "x"}, agents)
	got := SettleInstalls(pending, api.InstallSkillResponse{}, errors.New("boom"), "failed")
	for _, r := range got {
		if r.Status != "error" || r.Error != "boom" {
			t.Errorf("%+v", r)
		}
	}
	if len(got) != 2 || pending[0].Status == "error" {
		t.Errorf("%+v from %+v", got, pending)
	}
}

func TestInstallTarget(t *testing.T) {
	projects := []Project{{ID: "1", Path: "/one"}, {ID: "2", Path: "/two"}}
	skill := api.MarketSkill{Name: "s", Source: "github/o/r"}
	agents := []string{"claude"}
	var target InstallTarget
	target.SetToProject(true, nil)
	if target.ToProject(projects) {
		t.Error("chosen without a project to choose")
	}
	body, ok := target.Request(skill, agents, false, projects)
	if !ok || body.Scope != "global" || body.ProjectPath != nil || !slices.Equal(body.Skills, []string{"s"}) || *body.InstallAll {
		t.Errorf("global: %+v %v", body, ok)
	}
	if _, ok := target.Request(skill, nil, false, projects); ok {
		t.Error("no agent chosen")
	}

	target.SetToProject(true, projects)
	if _, ok := target.Request(skill, agents, false, projects); ok {
		t.Error("no project chosen")
	}
	target.ProjectID = "2"
	body, ok = target.Request(skill, agents, true, projects)
	if !ok || body.Scope != "project" || *body.ProjectPath != "/two" || body.Skills == nil || len(body.Skills) != 0 || !*body.InstallAll {
		t.Errorf("project: %+v %v", body, ok)
	}
	if target.Project(projects[:1]) != nil || target.ToProject(nil) {
		t.Error("a project that is gone still counts")
	}
	target.SetToProject(false, projects)
	if target.ProjectID != "" || target.ToProject(projects) {
		t.Errorf("switched off: %+v", target)
	}
}

// The body is what api.mcps.create sends for a deep link: the link's own
// transport, not the typed reading of it the dialog shows.
func TestADeepLinkedServerIsPostedAsTheLinkHasIt(t *testing.T) {
	const payload = `{"name":"n","transport":{"type":"stdio","command":"c","timeout":1.5,"extra":true}}`
	intent, key := ParseDeepLink("aghub://import?type=mcp&payload=" + base64.RawURLEncoding.EncodeToString([]byte(payload)))
	if intent == nil {
		t.Fatal(key)
	}
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		io.WriteString(w, `{}`)
	}))
	defer server.Close()
	_, _ = api.New(server.URL+"/api/v1").CreateLinkedMcp(context.Background(), "claude", "global", intent.Request(), "")

	const want = `{"name":"n","transport":{"command":"c","extra":true,"timeout":1.5,"type":"stdio"},"timeout":null}`
	if string(body) != want {
		t.Errorf("posted %s, want %s", body, want)
	}
	if shown := intent.TransportDto(); shown.Command != "c" || shown.Timeout != nil {
		t.Errorf("shown %+v", shown)
	}
}
