package query

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// source answers each request only when the test lets it, with its number.
type source struct {
	mu      sync.Mutex
	started int
	gates   []chan error
}

func (s *source) fetch(ctx context.Context) (int, error) {
	s.mu.Lock()
	s.started++
	n, gate := s.started, make(chan error, 1)
	s.gates = append(s.gates, gate)
	s.mu.Unlock()
	select {
	case err := <-gate:
		return n, err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func (s *source) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started
}

// wait blocks until request n has started.
func (s *source) wait(t *testing.T, n int) {
	t.Helper()
	eventually(t, func() bool { return s.count() >= n }, fmt.Sprintf("request %d never started", n))
}

func (s *source) answer(t *testing.T, n int, err error) {
	t.Helper()
	s.wait(t, n)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gates[n-1] <- err
}

func eventually(t *testing.T, ok func() bool, what string) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (k *clock) now() time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.t
}

func (k *clock) pass(d time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.t = k.t.Add(d)
}

func testClient(t *testing.T) (*Client, *clock, *[]time.Duration) {
	c, k := New(nil), &clock{t: time.Unix(0, 0)}
	var delays []time.Duration
	c.now = k.now
	c.after = func(d time.Duration) <-chan time.Time {
		delays = append(delays, d)
		ch := make(chan time.Time, 1)
		ch <- time.Time{}
		return ch
	}
	t.Cleanup(c.Close)
	return c, k, &delays
}

func got(t *testing.T, o *Observer[int], want int) {
	t.Helper()
	eventually(t, func() bool { s := o.State(); return !s.Fetching && s.Data == want },
		fmt.Sprintf("want %d, have %+v", want, o.State()))
}

func TestFreshDataIsReusedUntilStale(t *testing.T) {
	c, k, _ := testClient(t)
	s := &source{}
	o := Options[int]{Key: Key{"a"}, Fetch: s.fetch, StaleTime: time.Minute}
	first := Observe(c, o)
	second := Observe(c, o) // joins the request in flight
	if !first.State().Loading() {
		t.Error("not loading")
	}
	s.answer(t, 1, nil)
	got(t, second, 1)
	k.pass(59 * time.Second)
	Observe(c, o).Close()
	if s.count() != 1 {
		t.Fatalf("fresh data was asked for again: %d", s.count())
	}
	k.pass(time.Second)
	third := Observe(c, o)
	if third.State().Data != 1 {
		t.Error("stale data must still show")
	}
	s.answer(t, 2, nil)
	got(t, first, 2)
}

func TestOneRetryThenTheErrorKeepsTheData(t *testing.T) {
	c, _, delays := testClient(t)
	s := &source{}
	o := Observe(c, Options[int]{Key: Key{"a"}, Fetch: s.fetch, StaleTime: time.Minute})
	s.answer(t, 1, errors.New("x"))
	s.answer(t, 2, nil)
	got(t, o, 2)
	o.Refetch()
	s.answer(t, 3, errors.New("y"))
	s.answer(t, 4, errors.New("z"))
	eventually(t, func() bool { return o.State().Err != nil }, "no error")
	if st := o.State(); st.Data != 2 || st.Err.Error() != "z" || !slices.Equal(*delays, []time.Duration{time.Second, time.Second}) {
		t.Errorf("%+v delays %v", st, *delays)
	}
}

func TestAGoneBodyIsNotRetried(t *testing.T) {
	if bodyRetry(0, &api.HTTPError{Status: 404}) || !bodyRetry(0, &api.HTTPError{Status: 500}) || bodyRetry(1, errors.New("x")) {
		t.Error("wrong retry rule")
	}
}

func TestInvalidationReplacesARequestThatPredatesTheWrite(t *testing.T) {
	c, _, _ := testClient(t)
	s := &source{}
	list := Observe(c, Options[int]{Key: Key{"mcps", "list"}, Fetch: s.fetch, StaleTime: time.Minute})
	s.answer(t, 1, nil)
	got(t, list, 1)
	list.Refetch()
	s.wait(t, 2)
	c.McpsWritten()
	s.wait(t, 3)
	s.answer(t, 3, nil)
	got(t, list, 3)
	s.answer(t, 2, nil) // late, and ignored
	time.Sleep(10 * time.Millisecond)
	if list.State().Data != 3 {
		t.Errorf("the older answer won: %+v", list.State())
	}
}

func TestSkillWritesAskOnlyForWhatIsOnScreen(t *testing.T) {
	c, _, _ := testClient(t)
	shown, hidden, diff := &source{}, &source{}, &source{}
	list := Observe(c, Options[int]{Key: Key{"skills", "list", "global", ""}, Fetch: shown.fetch, StaleTime: time.Minute})
	other := Options[int]{Key: Key{"skills", "list", "project", "/p"}, Fetch: hidden.fetch, StaleTime: time.Minute}
	closed := Observe(c, other)
	d := Observe(c, Options[int]{Key: Key{"skills", "sources", "diff"}, Fetch: diff.fetch, StaleTime: time.Minute})
	shown.answer(t, 1, nil)
	hidden.answer(t, 1, nil)
	diff.answer(t, 1, nil)
	got(t, closed, 1)
	got(t, d, 1)
	closed.Close()
	c.SkillsWritten()
	shown.answer(t, 2, nil)
	got(t, list, 2)
	if hidden.count() != 1 || diff.count() != 1 {
		t.Errorf("unobserved %d, source diff %d", hidden.count(), diff.count())
	}
	// Both are stale all the same.
	Observe(c, other)
	hidden.wait(t, 2)
}

func TestABurstOfWritesCostsOneTrailingCheck(t *testing.T) {
	c, _, _ := testClient(t)
	s := &source{}
	check := Observe(c, Options[int]{Key: Key{"skills", "check-updates", "global", ""}, Fetch: s.fetch, StaleTime: time.Hour})
	s.wait(t, 1) // the first check is in flight when the writes land
	first := c.RefetchAfterWrite(updateChecks)
	second := c.RefetchAfterWrite(updateChecks)
	if s.count() != 1 {
		t.Fatal("the running check must be joined, not cancelled")
	}
	s.answer(t, 1, nil)
	s.wait(t, 2)
	// A write during the trailing check queues one more.
	third := c.RefetchAfterWrite(updateChecks)
	s.answer(t, 2, nil)
	s.answer(t, 3, nil)
	<-first
	<-second
	<-third
	got(t, check, 3)
	if s.count() != 3 {
		t.Errorf("%d checks", s.count())
	}
}

func TestCheckNowStartsItsOwnCheck(t *testing.T) {
	c, _, _ := testClient(t)
	s := &source{}
	o := Options[int]{Key: Key{"skills", "check-updates", "global", ""}, Fetch: s.fetch, StaleTime: time.Hour}
	result := make(chan int, 1)
	go func() {
		n, err := FetchFresh(t.Context(), c, o)
		if err != nil {
			t.Error(err)
		}
		result <- n
	}()
	s.answer(t, 1, nil)
	if n := <-result; n != 1 {
		t.Errorf("answer %d", n)
	}
}

func TestEditDropsTheRequestThatWouldUndoIt(t *testing.T) {
	c, _, _ := testClient(t)
	s := &source{}
	key := Key{"plugins", "list"}
	o := Observe(c, Options[int]{Key: key, Fetch: s.fetch})
	s.answer(t, 1, nil)
	got(t, o, 1)
	o.Refetch()
	s.wait(t, 2)
	restore := Edit(c, key, func(n int) int { return n + 10 })
	s.answer(t, 2, nil)
	time.Sleep(10 * time.Millisecond)
	if st := o.State(); st.Data != 11 || st.Fetching {
		t.Errorf("%+v", st)
	}
	restore()
	if o.State().Data != 1 {
		t.Errorf("%+v", o.State())
	}
}

func TestUnobservedEntriesExpire(t *testing.T) {
	c, k, _ := testClient(t)
	s, held := &source{}, &source{}
	kept := Options[int]{Key: Key{"a"}, Fetch: s.fetch, StaleTime: time.Hour}
	o := Observe(c, kept)
	s.answer(t, 1, nil)
	got(t, o, 1)
	o.Close()
	k.pass(defaultGC - time.Second)
	again := Observe(c, kept)
	if again.State().Data != 1 {
		t.Fatal("dropped too early")
	}
	again.Close()
	k.pass(defaultGC)
	if Observe(c, kept).State().HasData {
		t.Error("not dropped")
	}
	dialog := Holders(Key{"skill-holders"}, held.fetch)
	d := Observe(c, dialog)
	held.answer(t, 1, nil)
	got(t, d, 1)
	d.Close()
	if Observe(c, dialog).State().HasData {
		t.Error("a dialog's read outlived the dialog")
	}
}

func TestCloseReleasesWaiters(t *testing.T) {
	c, _, _ := testClient(t)
	s := &source{}
	Observe(c, Options[int]{Key: Key{"skills", "check-updates", "global", ""}, Fetch: s.fetch})
	s.wait(t, 1)
	done := c.RefetchAfterWrite(updateChecks)
	c.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("still waiting")
	}
	if s.count() != 1 {
		t.Errorf("%d requests", s.count())
	}
}

func TestTogglingAPluginMovesEveryViewAndRevertsOnRefusal(t *testing.T) {
	refuse, release := false, make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.Header().Set("Content-Type", "application/json")
		if refuse {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		io.WriteString(w, `{"id":"p","name":"new","version":"2","enabled":false}`)
	}))
	defer server.Close()
	a := api.New(server.URL + "/api/v1")
	c, _, _ := testClient(t)

	repo := "r"
	current := api.CCPluginResponse{ID: "p", Name: "old", Enabled: true, Repository: &repo}
	other := api.CCPluginResponse{ID: "q", Enabled: true}
	yes := true
	list := observed(t, c, Key{"plugins", "list"}, api.CCPluginListResponse{Plugins: []api.CCPluginResponse{current, other}})
	detail := observed(t, c, Key{"plugins", "detail", "p"}, api.CCPluginDetailResponse{ID: "p", Name: "old", Enabled: true, Repository: &repo, ProvidedSkills: []api.CCPluginSkillInfo{{}}})
	market := observed(t, c, Key{"plugins", "market"}, []api.CCPluginMarketResponse{{ID: "p", Enabled: &yes}})
	enabled := func() [3]bool {
		return [3]bool{list.State().Data.Plugins[0].Enabled, detail.State().Data.Enabled, *market.State().Data[0].Enabled}
	}

	for _, refused := range []bool{true, false} {
		refuse = refused
		done := make(chan error)
		go func() {
			_, err := c.TogglePlugin(context.Background(), a, current, false)
			done <- err
		}()
		eventually(t, func() bool { return enabled() == [3]bool{} }, "the switch did not move before the answer")
		release <- struct{}{}
		if err := <-done; (err != nil) != refused {
			t.Fatalf("refused %v: %v", refused, err)
		}
		if want := [3]bool{refused, refused, refused}; enabled() != want {
			t.Errorf("refused %v: %v", refused, enabled())
		}
	}
	p, d := list.State().Data.Plugins[0], detail.State().Data
	if p.Name != "new" || p.Repository == nil || d.Name != "new" || d.Repository == nil || len(d.ProvidedSkills) != 1 {
		t.Errorf("the answer was not merged over what was there: %+v %+v", p, d)
	}
	if !list.State().Data.Plugins[1].Enabled {
		t.Error("another plugin changed")
	}
}

func TestADeletedProviderLeavesTheListAtOnce(t *testing.T) {
	c, _, _ := testClient(t)
	refetch := make(chan struct{})
	calls := 0
	list := Observe(c, Options[[]api.InferenceProviderResponse]{Key: Key{"inference-providers", "list"}, StaleTime: Forever, Fetch: func(context.Context) ([]api.InferenceProviderResponse, error) {
		if calls++; calls > 1 {
			<-refetch
		}
		return []api.InferenceProviderResponse{{LatinName: "a"}, {LatinName: "b"}}[min(calls-1, 1):], nil
	}})
	eventually(t, func() bool { return list.State().HasData }, "no data")
	c.ProviderDeleted("a")
	if s := list.State(); len(s.Data) != 1 || s.Data[0].LatinName != "b" || !s.Fetching {
		t.Errorf("%+v", s)
	}
	close(refetch)
}

// observed is a query on screen already holding data.
func observed[T any](t *testing.T, c *Client, key Key, data T) *Observer[T] {
	t.Helper()
	o := Observe(c, Options[T]{Key: key, StaleTime: Forever, Fetch: func(context.Context) (T, error) { return data, nil }})
	eventually(t, func() bool { return o.State().HasData }, "no data")
	return o
}
