package api

import (
	"net/http"
	"time"
)

// installTimeout is what Rust gives an install or sync fetch before answering.
var installTimeout = 5 * time.Minute

// late is the answer to a fetch that failed because deadline passed, else err.
func late(deadline time.Time, message string, err error) error {
	if time.Now().Before(deadline) {
		return err
	}
	return fail(http.StatusRequestTimeout, "SKILLS_INSTALL_TIMEOUT", message+" timed out after 5 minutes")
}
