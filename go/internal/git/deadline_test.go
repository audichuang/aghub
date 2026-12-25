package git

import (
	"testing"
	"time"
)

// The nearer of the per-operation timeout and the absolute deadline wins.
func TestRestOperationDeadline(t *testing.T) {
	near, far := time.Now().Add(time.Minute), time.Now().Add(time.Hour)
	g := &GithubRest{Timeout: 30 * time.Minute, Deadline: near}
	if end, err := g.operationDeadline(); err != nil || !end.Equal(near) {
		t.Error("near deadline: ", end, err)
	}
	g.Deadline = far
	if end, err := g.operationDeadline(); err != nil || !end.Before(far) {
		t.Error("near timeout: ", end, err)
	}
	g.Deadline = time.Now().Add(-time.Second)
	if _, err := g.operationDeadline(); err == nil {
		t.Error("a deadline that passed is an error")
	}
}
