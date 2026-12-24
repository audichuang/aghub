package api

// The request layer behind the typed endpoints. It reproduces what the React
// app gets from ky in src/lib/api.ts: a budget per attempt, two retries for
// idempotent methods and the server's own message as the error text.

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	defaultTimeout = 10 * time.Second
	mutationBudget = 120 * time.Second // SKILL_MUTATION_TIMEOUT_MS
	fetchBudget    = 120 * time.Second // requests that clone a source
	repairBudget   = 300 * time.Second
	retryLimit     = 2
)

// ForwardTokensHeader carries git tokens to a remote aghub-api.
const ForwardTokensHeader = "X-Aghub-Git-Tokens"

// BulkApplyTimeout is the budget of one apply-updates body of count names.
func BulkApplyTimeout(count int) time.Duration {
	return min(120*time.Second+time.Duration(count)*30*time.Second, 900*time.Second)
}

type RejectedTargetReader struct {
	Agent   string `json:"agent"`
	Managed bool   `json:"managed"`
}

type RejectedTarget struct {
	Agent   string                 `json:"agent"`
	Reason  string                 `json:"reason"`
	Kind    string                 `json:"kind,omitzero"`
	Path    string                 `json:"path,omitzero"`
	Readers []RejectedTargetReader `json:"readers,omitzero"`
}

// ErrorBody is what aghub-api answers a failure with.
type ErrorBody struct {
	Error           string           `json:"error,omitzero"`
	Code            string           `json:"code,omitzero"`
	RejectedTargets []RejectedTarget `json:"rejected_targets,omitzero"`
}

// HTTPError is an answered failure. Body is nil when the answer carried none.
type HTTPError struct {
	Method, URL string
	Status      int
	Body        *ErrorBody
}

func (e *HTTPError) Error() string {
	if e.Body != nil && e.Body.Error != "" {
		return e.Body.Error
	}
	status := strings.TrimSpace(fmt.Sprintf("%d %s", e.Status, http.StatusText(e.Status)))
	return fmt.Sprintf("Request failed with status code %s: %s %s", status, e.Method, e.URL)
}

// TimeoutError means the budget ran out: the server may still finish the work.
type TimeoutError struct {
	Method, URL string
	Err         error
}

func (e *TimeoutError) Error() string { return "Request timed out: " + e.Method + " " + e.URL }
func (e *TimeoutError) Unwrap() error { return e.Err }

// NetworkError means no answer arrived.
type NetworkError struct {
	Method, URL string
	Err         error
}

func (e *NetworkError) Error() string {
	return "Request failed due to a network error: " + e.Method + " " + e.URL
}
func (e *NetworkError) Unwrap() error { return e.Err }

// ErrorBodyOf returns the body of an answered failure, or nil.
func ErrorBodyOf(err error) *ErrorBody {
	var e *HTTPError
	if errors.As(err, &e) {
		return e.Body
	}
	return nil
}

// ErrorCode returns the server's machine code, or "".
func ErrorCode(err error) string {
	if body := ErrorBodyOf(err); body != nil {
		return body.Code
	}
	return ""
}

// IsStatus reports an answered failure with that status.
func IsStatus(err error, status int) bool {
	var e *HTTPError
	return errors.As(err, &e) && e.Status == status
}

// EncodeURIComponent escapes as JavaScript's encodeURIComponent does.
func EncodeURIComponent(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.!~*'()", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

type request struct {
	method, path string
	query        url.Values
	body         any
	timeout      time.Duration // per attempt; 0 is defaultTimeout
	forward      string        // ForwardTokensHeader, "" sends none
}

// MarshalBody writes a request body as JSON.stringify would: empty lists as [],
// no HTML escaping.
func MarshalBody(v any) ([]byte, error) {
	return json.Marshal(v, json.Deterministic(true))
}

// call sends r and decodes a 2xx answer into out, which may be nil.
func (c *Client) call(ctx context.Context, r request, out any) error {
	var payload []byte
	if r.body != nil {
		var err error
		if payload, err = MarshalBody(r.body); err != nil {
			return err
		}
	}
	target := c.Base + "/" + r.path
	if len(r.query) > 0 {
		target += "?" + r.query.Encode()
	}
	retriable := slices.Contains([]string{http.MethodGet, http.MethodPut, http.MethodDelete}, r.method)
	for attempt := 0; ; attempt++ {
		data, retryAfter, err := c.attempt(ctx, r, target, payload)
		if err == nil {
			if out == nil {
				return nil
			}
			return json.Unmarshal(data, out, jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !retriable || attempt >= retryLimit {
			return err
		}
		wait := c.backoff() << attempt
		var answered *HTTPError
		var unreached *NetworkError
		switch {
		case errors.As(err, &answered):
			switch answered.Status {
			case 408, 500, 502, 504:
			case 413, 429, 503:
				if after, ok := parseRetryAfter(retryAfter); ok {
					wait = after
				} else if answered.Status == 413 {
					return err
				}
			default:
				return err
			}
		case !errors.As(err, &unreached):
			return err
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *Client) attempt(ctx context.Context, r request, target string, payload []byte) (data []byte, retryAfter string, err error) {
	budget := r.timeout
	if budget == 0 {
		budget = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, target, body)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.forward != "" {
		req.Header.Set(ForwardTokensHeader, r.forward)
	}
	// The budget above replaces the client's own timeout, which a large batch
	// outlives.
	h := *c.HTTP
	h.Timeout = 0
	res, err := h.Do(req)
	if err == nil {
		defer res.Body.Close()
		data, err = io.ReadAll(res.Body)
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, "", &TimeoutError{r.method, target, err}
	case err != nil:
		return nil, "", &NetworkError{r.method, target, err}
	case res.StatusCode < 200 || res.StatusCode > 299:
		failed := &HTTPError{Method: r.method, URL: target, Status: res.StatusCode}
		var parsed ErrorBody
		if strings.Contains(res.Header.Get("Content-Type"), "json") && json.Unmarshal(data, &parsed) == nil {
			failed.Body = &parsed
		}
		return nil, res.Header.Get("Retry-After"), failed
	}
	return data, "", nil
}

func (c *Client) backoff() time.Duration {
	if c.retryDelay > 0 {
		return c.retryDelay
	}
	return 300 * time.Millisecond
}

// shortcut: only Retry-After, not ky's RateLimit-Reset family; aghub-api sends
// neither.
func parseRetryAfter(v string) (time.Duration, bool) {
	if seconds, err := strconv.Atoi(v); err == nil && seconds >= 0 {
		return time.Duration(seconds) * time.Second, true
	}
	if at, err := http.ParseTime(v); err == nil {
		return max(0, time.Until(at)), true
	}
	return 0, false
}

// fetch is call for an answer of one type.
func fetch[T any](ctx context.Context, c *Client, r request) (T, error) {
	var out T
	err := c.call(ctx, r, &out)
	return out, err
}
