// Package api is a client of aghub-api's /api/v1. Its types mirror the DTOs in
// crates/api.
package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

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
