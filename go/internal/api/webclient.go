package api

import (
	"net/http"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
)

// webClient goes through the system's proxy, as every download of the CLI does.
func webClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: git.ThroughProxy(http.DefaultTransport.(*http.Transport).Clone())}
}
