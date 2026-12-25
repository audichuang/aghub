package api

import (
	"context"
	"time"
)

// NetworkReport is what "doctor --network" reports (Go only).
type NetworkReport struct {
	Proxy struct {
		Source      string   `json:"source"` // "environment", "system" or "none"
		URL         string   `json:"url,omitzero"`
		PACURL      string   `json:"pacUrl,omitzero"`
		AuthSchemes []string `json:"authSchemes,omitzero"`
	} `json:"proxy"`
	// Interceptor is the company authority that signs what comes from the web.
	Interceptor string `json:"interceptor,omitzero"`
	Routes      []struct {
		Route  string `json:"route"`
		OK     bool   `json:"ok"`
		Detail string `json:"detail"`
	} `json:"routes"`
	Advice []string `json:"advice"`
	// AdviceCodes name the lines of Advice; a server without them has only
	// the English.
	AdviceCodes []struct {
		Code   string            `json:"code"`
		Values map[string]string `json:"values,omitzero"`
	} `json:"adviceCodes,omitzero"`
	// Share is the report without credentials or the user's name.
	Share string `json:"share"`
}

// NetworkCheck tries every route, which on a network that hangs takes a while.
func (c *Client) NetworkCheck(ctx context.Context) (NetworkReport, error) {
	return fetch[NetworkReport](ctx, c, request{method: "POST", path: "doctor/network", timeout: 3 * time.Minute})
}
