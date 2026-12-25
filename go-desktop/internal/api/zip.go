package api

// The way past a network where git is blocked (Go only; the headers are
// go/internal/api/archive.go's). A request no route got through offers the user
// the ZIP, uploads it and runs again with it, so that what was started finishes.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	archiveHeader = "X-Aghub-Archive"
	viaZipHeader  = "X-Aghub-Via-Zip"
	blockedHeader = "X-Aghub-Blocked"
	noTokenHeader = "X-Aghub-No-Token"

	// zipTTL is how long a chosen ZIP answers for its zipKey without asking
	// again. The server removes the upload a minute later.
	zipTTL       = 10 * time.Minute
	uploadBudget = 10 * time.Minute
)

// Blocked is a source no route got through to, and where a browser gets its ZIP.
type Blocked struct {
	Source string `json:"source"`
	// Ref is the branch, tag or commit wanted, "" for the default branch.
	Ref         string         `json:"ref,omitzero"`
	Marketplace string         `json:"marketplace,omitzero"`
	Download    string         `json:"download,omitzero"`
	Routes      []BlockedRoute `json:"routes"`
}

// Name tells the source and its ref to the user.
func (b Blocked) Name() string {
	if b.Ref == "" {
		return b.Source
	}
	return b.Source + " (" + b.Ref + ")"
}

// zipKey is what one ZIP answers for: a source at one ref. A ZIP of another
// branch would put that branch's content into the installed skills.
type zipKey struct{ source, ref string }

func (b Blocked) key() zipKey { return zipKey{b.Source, b.Ref} }

// BlockedRoute is one way tried: github-api, git-https or zip-download.
type BlockedRoute struct {
	Route  string `json:"route"`
	Reason string `json:"reason"`
}

func blockedOf(h http.Header) []Blocked {
	text, err := base64.StdEncoding.DecodeString(h.Get(blockedHeader))
	var out []Blocked
	if err != nil || json.Unmarshal(text, &out) != nil {
		return nil
	}
	return out
}

// ZIPNote hears whether the web's ZIP stood in for git unasked, which a success
// message says, and whether a ZIP the user chose served a request.
type ZIPNote struct{ used, uploaded atomic.Bool }

// Uploaded reports that a chosen ZIP did: it holds one source, so nothing else
// was done by that request.
func (n *ZIPNote) Uploaded() bool { return n.uploaded.Load() }

// Used reports that it did.
func (n *ZIPNote) Used() bool { return n.used.Load() }

type zipNoteKey struct{}

// Context returns ctx with requests that report to the note.
func (n *ZIPNote) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, zipNoteKey{}, n)
}

func noteZIP(ctx context.Context) {
	if n, ok := ctx.Value(zipNoteKey{}).(*ZIPNote); ok {
		n.used.Store(true)
	}
}

type chosenZIP struct {
	id string
	at time.Time
}

type scopeKey struct{ scope, root string }

type zipState struct {
	mu     sync.Mutex
	chosen map[zipKey]chosenZIP
	// unreached is what the last check of each scope could not judge.
	unreached map[scopeKey][]Blocked
	asking    sync.Mutex // one question at a time
}

// Unreached are the sources the last update check of the scope could not get
// to. A page shows them; only the user's action asks for their ZIPs.
func (c *Client) Unreached(scope, root string) []Blocked {
	c.zips.mu.Lock()
	defer c.zips.mu.Unlock()
	return slices.Clone(c.zips.unreached[scopeKey{scope, root}])
}

func (c *Client) setUnreached(scope, root string, blocked []Blocked) {
	c.zips.mu.Lock()
	defer c.zips.mu.Unlock()
	if c.zips.unreached == nil {
		c.zips.unreached = map[scopeKey][]Blocked{}
	}
	c.zips.unreached[scopeKey{scope, root}] = blocked
}

func (c *Client) chosen(key zipKey) string {
	c.zips.mu.Lock()
	defer c.zips.mu.Unlock()
	if z, ok := c.zips.chosen[key]; ok && time.Since(z.at) < zipTTL {
		return z.id
	}
	return ""
}

func (c *Client) forgetZIP(key zipKey) {
	c.zips.mu.Lock()
	z, ok := c.zips.chosen[key]
	delete(c.zips.chosen, key)
	c.zips.mu.Unlock()
	if ok {
		c.dropUpload(z.id)
	}
}

// dropUpload has the server remove a ZIP nothing will name again. Best effort:
// the server removes it in its own time anyway.
func (c *Client) dropUpload(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = c.call(ctx, request{method: "DELETE", path: "archives/" + url.PathEscape(id)}, nil)
}

// UseZIP uploads the ZIP at path and has it answer for b from now on.
func (c *Client) UseZIP(ctx context.Context, b Blocked, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, uploadBudget)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+"/archives", io.NopCloser(f))
	if err != nil {
		return "", err
	}
	req.ContentLength = info.Size()
	req.Header.Set("Content-Type", "application/zip")
	h := *c.HTTP
	h.Timeout = 0
	res, err := h.Do(req)
	if err != nil {
		return "", &NetworkError{req.Method, req.URL.String(), err}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return "", &NetworkError{req.Method, req.URL.String(), err}
	}
	if res.StatusCode != http.StatusCreated {
		failed := &HTTPError{Method: req.Method, URL: req.URL.String(), Status: res.StatusCode}
		var body ErrorBody
		if json.Unmarshal(data, &body) == nil {
			failed.Body = &body
		}
		return "", failed
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", err
	}
	c.zips.mu.Lock()
	if c.zips.chosen == nil {
		c.zips.chosen = map[zipKey]chosenZIP{}
	}
	old, replaced := c.zips.chosen[b.key()]
	c.zips.chosen[b.key()] = chosenZIP{out.ID, time.Now()}
	c.zips.mu.Unlock()
	if replaced && old.id != out.ID {
		c.dropUpload(old.id)
	}
	return out.ID, nil
}

// zipFor is the upload that stands in for b's source: the one chosen lately, or,
// when the request may ask, the one the user picks now. "" means none.
func (c *Client) zipFor(ctx context.Context, b Blocked, ask bool) (string, error) {
	if id := c.chosen(b.key()); id != "" {
		noteZIP(ctx) // the user chose it for another step
		return id, nil
	}
	if !ask || c.AskZIP == nil {
		return "", nil
	}
	c.zips.asking.Lock()
	defer c.zips.asking.Unlock()
	if id := c.chosen(b.key()); id != "" {
		return id, nil
	}
	path := c.AskZIP(ctx, b)
	if path == "" {
		return "", nil
	}
	return c.UseZIP(ctx, b, path)
}

// orFromZIP runs a blocked request again with the source's ZIP. Only a write
// asks for one; a read takes one already chosen.
func (c *Client) orFromZIP(ctx context.Context, r request, target string, payload []byte, data []byte, header http.Header, err error) ([]byte, http.Header, error) {
	blocked := blockedOf(header)
	if len(blocked) == 0 {
		return data, header, err
	}
	// Updating every plugin spans marketplaces, which one ZIP cannot serve.
	ask := r.method != http.MethodGet && !strings.HasPrefix(r.path, "plugins-market")
	id, zipErr := c.zipFor(ctx, blocked[0], ask)
	if zipErr != nil {
		return nil, header, zipErr
	}
	if id == "" {
		return data, header, err
	}
	if n, ok := ctx.Value(zipNoteKey{}).(*ZIPNote); ok {
		n.uploaded.Store(true)
	}
	r.archive = id
	data, header, err = c.retrying(ctx, r, target, payload)
	// A write of installed skills fails inside a 200, see go/internal/api.
	if err != nil || bytes.Contains(data, []byte(`"ARCHIVE_UNUSABLE"`)) {
		c.forgetZIP(blocked[0].key())
	}
	return data, header, err
}

// narrow is r for b's source and ref alone, read from the upload id.
func (b Blocked) narrow(r request, id string) request {
	r.archive = id
	r.query = cloneValues(r.query)
	r.query.Set("source", b.Source)
	if b.Ref != "" {
		r.query.Set("git_ref", b.Ref)
	}
	return r
}

// checkFromZIP judges the blocked sources of a check by the ZIPs already chosen
// and returns those it left unjudged. A check runs by itself, so it never asks,
// and one bad source does not take the others' rows with it.
func (c *Client) checkFromZIP(ctx context.Context, r request, header http.Header, rows []SkillUpdateResponse) (unreached []Blocked, err error) {
	for _, b := range blockedOf(header) {
		id, _ := c.zipFor(ctx, b, false) // only asking and uploading can fail
		if id == "" {
			unreached = append(unreached, b)
			continue
		}
		var judged updateList
		if err := c.call(ctx, b.narrow(r, id), &judged); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			c.forgetZIP(b.key())
			unreached = append(unreached, b)
			continue
		}
		// A ZIP that judged nothing is the wrong or a broken file. One row among
		// several may just be gone from the source.
		useless := true
		for _, row := range judged {
			useless = useless && row.Status == "uncheckable"
			if row.Status == "uncheckable" && row.Reason == "network" {
				row.Reason = "zip" // nothing went over the network
			}
			i := slices.IndexFunc(rows, func(x SkillUpdateResponse) bool { return x.Name == row.Name && x.Scope == row.Scope })
			if i >= 0 {
				rows[i] = row
			}
		}
		if useless {
			c.forgetZIP(b.key())
			unreached = append(unreached, b)
		}
	}
	return unreached, nil
}

// applyFromZIP runs a batch of updates again for every blocked source and ref,
// with the ZIP of just that one: its skills may follow several refs.
func (c *Client) applyFromZIP(ctx context.Context, r request, header http.Header, rows []ApplySkillUpdateResponse) error {
	for _, b := range blockedOf(header) {
		id, err := c.zipFor(ctx, b, true)
		if err != nil {
			return err
		}
		if id == "" {
			continue
		}
		var applied ApplySkillUpdatesResponse
		if err := c.call(ctx, b.narrow(r, id), &applied); err != nil {
			c.forgetZIP(b.key())
			return err
		}
		useless := false
		for _, row := range applied.Results {
			useless = useless || row.Code != nil && *row.Code == "ARCHIVE_UNUSABLE"
			if i := slices.IndexFunc(rows, func(x ApplySkillUpdateResponse) bool { return x.Name == row.Name }); i >= 0 {
				rows[i] = row
			}
		}
		if useless {
			c.forgetZIP(b.key())
		}
	}
	return nil
}
