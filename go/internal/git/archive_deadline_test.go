package git

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A download that keeps making progress never stalls; only the deadline ends it.
func TestWebDownloadEndsAtTheDeadline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for r.Context().Err() == nil {
			io.WriteString(w, "x")
			w.(http.Flusher).Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}))
	defer server.Close()
	started := time.Now()
	res, err := webDo(started.Add(300*time.Millisecond), http.MethodGet, server.URL, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if _, err := io.Copy(io.Discard, res.Body); err == nil || time.Since(started) > 5*time.Second {
		t.Fatalf("ended after %v with %v", time.Since(started), err)
	}
}
