// Package query is the part of react-query the app depends on: one cache entry
// per key, stale times, a retry, refetching what is on screen after a write,
// and one trailing update check after a burst of writes.
package query

import (
	"context"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

// Key names one entry; a prefix of it names a family.
type Key []string

// Forever is a stale time that only an invalidation ends.
const Forever = time.Duration(math.MaxInt64)

const defaultGC = 5 * time.Minute

// Options is one query as a screen reads it.
type Options[T any] struct {
	Key       Key
	Fetch     func(context.Context) (T, error)
	StaleTime time.Duration
	// GCTime is how long an unread entry is kept: 0 is five minutes, negative
	// drops it with its last observer.
	GCTime time.Duration
	// Retry says whether to try again after failures earlier failures; nil
	// retries once.
	Retry    func(failures int, err error) bool
	Disabled bool
}

// State is what an entry holds. Data outlives a later failure.
type State[T any] struct {
	Data      T
	HasData   bool
	Err       error
	Fetching  bool
	UpdatedAt time.Time
}

// Loading reports a first answer still on its way.
func (s State[T]) Loading() bool { return !s.HasData && s.Fetching }

type entry struct {
	key   Key
	fetch func(context.Context) (any, error)
	retry func(int, error) bool
	gc    time.Duration

	observers int
	enabled   []time.Duration // the stale time of each enabled observer
	idleSince time.Time

	data        any
	hasData     bool
	err         error
	updatedAt   time.Time
	invalidated bool

	// gen numbers the request whose answer counts; done closes with it.
	gen  int
	done chan struct{}

	// dirty is a write no started check has seen; drain closes when one has.
	dirty bool
	drain chan struct{}
}

// Client is the cache of one connection. Switching connections closes it and
// makes another.
type Client struct {
	mu      sync.Mutex
	entries map[string]*entry
	changed func()
	ctx     context.Context
	cancel  context.CancelFunc
	offline bool
	prefs   sync.Mutex // one preference change at a time

	// Tests replace these.
	now   func() time.Time
	after func(time.Duration) <-chan time.Time
}

// New returns an empty cache; changed, which may be nil, is called whenever
// something a screen shows may differ.
func New(changed func()) *Client {
	if changed == nil {
		changed = func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Client{entries: map[string]*entry{}, changed: changed, ctx: ctx, cancel: cancel, now: time.Now, after: time.After}
}

// Close aborts every request and drops every answer still to come.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cancel()
	for _, e := range c.entries {
		c.abandon(e)
	}
}

func (c *Client) closed() bool { return c.ctx.Err() != nil }

// abandon drops the request in flight and releases who waits for it.
func (c *Client) abandon(e *entry) {
	e.gen++
	if e.done != nil {
		close(e.done)
		e.done = nil
	}
}

func id(k Key) string { return strings.Join(k, "\x00") }

func (c *Client) sweep() {
	for name, e := range c.entries {
		if e.observers == 0 && e.done == nil && e.drain == nil && c.now().Sub(e.idleSince) >= e.gc {
			delete(c.entries, name)
		}
	}
}

// build finds or makes the entry of o; the latest caller's fetch is used.
func build[T any](c *Client, o Options[T]) *entry {
	c.sweep()
	e := c.entries[id(o.Key)]
	if e == nil {
		e = &entry{key: slices.Clone(o.Key), idleSince: c.now()}
		c.entries[id(o.Key)] = e
	}
	e.fetch = func(ctx context.Context) (any, error) { return o.Fetch(ctx) }
	e.retry = o.Retry
	if e.retry == nil {
		e.retry = func(failures int, _ error) bool { return failures < 1 }
	}
	switch {
	case o.GCTime == 0:
		e.gc = defaultGC
	default:
		e.gc = max(o.GCTime, 0)
	}
	return e
}

func (c *Client) stale(e *entry, staleTime time.Duration) bool {
	return e.invalidated || !e.hasData || c.now().Sub(e.updatedAt) >= staleTime
}

// start begins a request, or joins the one in flight. restart replaces one in
// flight over data already shown, which may predate the write that asks.
func (c *Client) start(e *entry, restart bool) <-chan struct{} {
	if c.closed() {
		done := make(chan struct{})
		close(done)
		return done
	}
	if e.done != nil && !(restart && e.hasData) {
		return e.done
	}
	if e.done == nil {
		e.done = make(chan struct{})
		if !e.hasData {
			e.err = nil
		}
	}
	e.gen++
	go c.run(e, e.gen, e.fetch, e.retry)
	return e.done
}

func (c *Client) run(e *entry, gen int, fetch func(context.Context) (any, error), retry func(int, error) bool) {
	c.changed()
	var data any
	var err error
	for failures := 0; ; failures++ {
		data, err = fetch(c.ctx)
		if err == nil || !retry(failures, err) {
			break
		}
		select {
		case <-c.after(min(time.Second<<min(failures, 5), 30*time.Second)):
		case <-c.ctx.Done():
			return
		}
		c.mu.Lock()
		replaced := e.gen != gen
		c.mu.Unlock()
		if replaced {
			return
		}
	}
	c.mu.Lock()
	if e.gen != gen {
		c.mu.Unlock()
		return
	}
	e.err, e.invalidated = err, err != nil
	if err == nil {
		e.data, e.hasData, e.updatedAt = data, true, c.now()
	}
	close(e.done)
	e.done = nil
	if e.observers == 0 {
		e.idleSince = c.now()
	}
	c.mu.Unlock()
	c.changed()
}

func stateOf[T any](e *entry) State[T] {
	data, _ := e.data.(T)
	return State[T]{Data: data, HasData: e.hasData, Err: e.err, Fetching: e.done != nil, UpdatedAt: e.updatedAt}
}

// Observer is one screen's interest in a query: while it is open and enabled,
// writes refetch the query.
type Observer[T any] struct {
	c      *Client
	e      *entry
	stale  time.Duration
	on     bool
	closed bool
}

// Observe opens an observer and fetches when the entry is stale.
func Observe[T any](c *Client, o Options[T]) *Observer[T] {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := build(c, o)
	e.observers++
	if !o.Disabled {
		e.enabled = append(e.enabled, o.StaleTime)
		if c.stale(e, o.StaleTime) {
			c.start(e, false)
		}
	}
	return &Observer[T]{c: c, e: e, stale: o.StaleTime, on: !o.Disabled}
}

func (o *Observer[T]) State() State[T] {
	o.c.mu.Lock()
	defer o.c.mu.Unlock()
	return stateOf[T](o.e)
}

// Refetch asks again, enabled or not.
func (o *Observer[T]) Refetch() {
	o.c.mu.Lock()
	defer o.c.mu.Unlock()
	o.c.start(o.e, true)
}

func (o *Observer[T]) Close() {
	c := o.c
	c.mu.Lock()
	defer c.mu.Unlock()
	if o.closed {
		return
	}
	o.closed = true
	o.e.observers--
	if o.on {
		i := slices.Index(o.e.enabled, o.stale)
		o.e.enabled = slices.Delete(o.e.enabled, i, i+1)
	}
	if o.e.observers == 0 {
		o.e.idleSince = c.now()
		c.sweep()
	}
}

func (c *Client) each(prefix Key, f func(*entry)) {
	for _, e := range c.entries {
		if len(e.key) >= len(prefix) && slices.Equal(e.key[:len(prefix)], prefix) {
			f(e)
		}
	}
}

// Invalidate marks a family stale; refetch also asks again for those on screen.
func (c *Client) Invalidate(prefix Key, refetch bool) {
	c.mu.Lock()
	c.each(prefix, func(e *entry) {
		e.invalidated = true
		if refetch && len(e.enabled) > 0 {
			c.start(e, true)
		}
	})
	c.mu.Unlock()
	c.changed()
}

// Refetch asks again for the family's queries on screen.
func (c *Client) Refetch(prefix Key) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.each(prefix, func(e *entry) {
		if len(e.enabled) > 0 {
			c.start(e, true)
		}
	})
}

// SetOnline tells whether this machine has a network, which it is taken to have
// until told otherwise. Coming back refetches what is stale on screen. Unlike
// react-query it holds no request back while offline: the server is local.
func (c *Client) SetOnline(online bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	back := online && c.offline
	c.offline = !online
	if !back {
		return
	}
	for _, e := range c.entries {
		if len(e.enabled) > 0 && c.stale(e, slices.Min(e.enabled)) {
			c.start(e, false)
		}
	}
}

// Edit changes cached data ahead of a write, dropping a request in flight that
// would overwrite it. restore puts the old data back.
func Edit[T any](c *Client, key Key, change func(T) T) (restore func()) {
	c.mu.Lock()
	e := c.entries[id(key)]
	var old T
	ok := e != nil && e.hasData
	if ok {
		old, ok = e.data.(T)
	}
	if !ok {
		c.mu.Unlock()
		return func() {}
	}
	c.abandon(e)
	e.data = change(old)
	c.mu.Unlock()
	c.changed()
	return func() {
		c.mu.Lock()
		e.data = old
		c.mu.Unlock()
		c.changed()
	}
}

// afterWrite ends once a request that started after this call has answered.
// Calls made before it starts share it.
func (c *Client) afterWrite(e *entry) <-chan struct{} {
	e.dirty = true
	if e.drain != nil {
		return e.drain
	}
	drain := make(chan struct{})
	e.drain = drain
	go func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for e.dirty && !c.closed() {
			// A request already running may predate the write: wait it out,
			// and only one started here covers it.
			if e.done == nil {
				e.dirty = false
				c.start(e, false)
			}
			wait := e.done
			c.mu.Unlock()
			<-wait
			c.mu.Lock()
		}
		e.drain = nil
		close(drain)
	}()
	return drain
}

// RefetchAfterWrite refreshes every answer of the family a screen shows: one
// being observed, or, when online, a held back one already showing an answer.
// The returned channel closes when all have answered.
func (c *Client) RefetchAfterWrite(prefix Key) <-chan struct{} {
	c.mu.Lock()
	var drains []<-chan struct{}
	c.each(prefix, func(e *entry) {
		if len(e.enabled) > 0 || (e.observers > 0 && e.hasData && !c.offline) {
			drains = append(drains, c.afterWrite(e))
		}
	})
	c.mu.Unlock()
	all := make(chan struct{})
	go func() {
		for _, d := range drains {
			<-d
		}
		close(all)
	}()
	return all
}

// FetchFresh waits for an answer to a request that started after this call,
// whether or not anything observes the query: a button that means "check now".
func FetchFresh[T any](ctx context.Context, c *Client, o Options[T]) (T, error) {
	c.mu.Lock()
	e := build(c, o)
	done := c.afterWrite(e)
	c.mu.Unlock()
	var zero T
	select {
	case <-done:
	case <-ctx.Done():
		return zero, ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed() {
		return zero, context.Canceled
	}
	s := stateOf[T](e)
	if s.Err != nil {
		return zero, s.Err
	}
	return s.Data, nil
}
