// Package api is the part of aghub-api's /api/v1 the ported screens call. The
// types mirror the DTOs in crates/api, keeping only the fields that are read.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Agent struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type Availability struct {
	ID          string `json:"id"`
	IsAvailable bool   `json:"is_available"`
}

type Disabled struct {
	Agents []string `json:"agents"`
}

type Skill struct {
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	SourcePath    string   `json:"source_path"`
	CanonicalPath string   `json:"canonical_path"`
	Tools         []string `json:"tools"`
	Source        string   `json:"source"`
	Agent         string   `json:"agent"`
}

type LockEntry struct {
	Name            string `json:"name"`
	Source          string `json:"source"`
	SourceType      string `json:"sourceType"`
	SourceURL       string `json:"sourceUrl"`
	SkillFolderHash string `json:"skillFolderHash"`
	ContentHash     string `json:"contentHash"`
}

type Lock struct {
	Skills []LockEntry `json:"skills"`
}

type Update struct {
	Name    string `json:"name"`
	Scope   string `json:"scope"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	NewName string `json:"newName"`
}

// Updates is the check-updates answer. aghub-api answers an object holding the
// rows; an older one on a remote host answers the bare array. src/lib/api.ts
// accepts both.
type Updates []Update

func (u *Updates) UnmarshalJSON(b []byte) error {
	if bytes.HasPrefix(b, []byte("[")) {
		return json.Unmarshal(b, (*[]Update)(u))
	}
	var body struct {
		Results []Update `json:"results"`
	}
	err := json.Unmarshal(b, &body)
	*u = body.Results
	return err
}

type Usage struct {
	Name       string `json:"name"`
	UsageCount int    `json:"usage_count"`
	LastUsedAt int64  `json:"last_used_at"`
}

type TreeNode struct {
	Name     string     `json:"name"`
	Path     string     `json:"path"`
	Kind     string     `json:"kind"`
	Children []TreeNode `json:"children"`
}

// Client talks to one aghub-api.
type Client struct {
	Base string // as http://127.0.0.1:8899/api/v1
	HTTP *http.Client

	retryDelay time.Duration // tests shorten it
}

func New(base string) *Client {
	// The update check clones each source, so it has no short deadline.
	return &Client{Base: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 5 * time.Minute}}
}

// Unreachable reports an error that no server answered.
func Unreachable(err error) bool {
	var u *url.Error
	return errors.As(err, &u)
}

// Get decodes the JSON answer of path, relative to Base, into out.
func (c *Client) Get(ctx context.Context, path string, query url.Values, out any) error {
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return c.do(ctx, http.MethodGet, path, nil, out)
}

// Post sends body as JSON and ignores the answer.
func (c *Client) Post(ctx context.Context, path string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, path, bytes.NewReader(b), nil)
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.Base+"/"+path, body)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s", method, path, res.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}
