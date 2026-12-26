package mcp

import (
	"errors"
	"net/url"
)

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// reason is what went wrong, without the URL a transport error carries.
func reason(err error) string {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err.Error()
	}
	return err.Error()
}
