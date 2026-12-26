// Package api is a client of aghub-api's /api/v1. Its types mirror the DTOs in
// crates/api.
package api

import (
	"context"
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

	// AskZIP offers the two ways past a blocked source and returns the ZIP the
	// user chose, "" for none. It is called off the UI thread and waits for the
	// answer; nil never asks.
	AskZIP func(context.Context, Blocked) (path string)
	// GitTokens is the ForwardTokensHeader value holding this machine's tokens
	// for sources, "" for none. It belongs to one server, so that no token
	// reaches another: only a remote that takes them has it.
	GitTokens func(sources []string) (string, error)

	zips       *zipState     // shared by the copies of a client
	retryDelay time.Duration // tests shorten it
}

func New(base string) *Client {
	// The update check clones each source, so it has no short deadline.
	return &Client{Base: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 5 * time.Minute}, zips: &zipState{}}
}

// Unreachable reports an error that no server answered.
func Unreachable(err error) bool {
	var u *url.Error
	return errors.As(err, &u)
}
