package skillimport

import (
	"errors"
	"strings"
	"testing"
)

func TestReasonBreaks(t *testing.T) {
	got := reason(errors.New("GET http://ghp_x@127.0.0.1/diff?scope=global&source=https%3A%2F%2Fgithub.com%2Facme failed"))
	if strings.ReplaceAll(got, "\u200b", "") != "GET http://127.0.0.1/diff?scope=global&source=https%3A%2F%2Fgithub.com%2Facme failed" {
		t.Errorf("changed the text: %q", got)
	}
	for _, run := range strings.FieldsFunc(got, func(r rune) bool { return strings.ContainsRune(" /?-\u200b", r) }) {
		if len(run) >= 30 {
			t.Errorf("no line can end in %q", run)
		}
	}
	if got := reason(errors.New("clone of https://github.com/acme/agent-skills failed")); strings.Contains(got, "\u200b") {
		t.Errorf("broke an ordinary message: %q", got)
	}
}
