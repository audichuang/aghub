package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The open routes answer 200 when they fail, with the reason as text.
func TestOpenSaysWhyItFailed(t *testing.T) {
	const why = "Failed to open editor: program not found"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, why) }))
	defer srv.Close()
	c := New(srv.URL)
	for name, err := range map[string]error{
		"editor": c.OpenWithEditor(context.Background(), "p", "vs_code"),
		"folder": c.OpenSkillFolder(context.Background(), "p"),
	} {
		if err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
