//go:build !windows

package git

import (
	"net/http"
	"net/url"
)

// systemSignIn sends a request through a proxy as the logged-in user; nil where
// the system has no way to.
var systemSignIn func(*http.Request, *url.URL) (*http.Response, error)

func pacProxy(SystemProxy, *url.URL) (*url.URL, error) { return nil, ErrPACUnsupported }
