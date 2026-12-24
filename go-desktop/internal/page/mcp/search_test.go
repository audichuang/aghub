package mcp

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// The order is Fuse's: testdata/search.json is what Fuse itself answered.
func TestRankMatchesFuse(t *testing.T) {
	b, err := os.ReadFile("testdata/search.json")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Groups []struct {
			MergeKey string
			Items    []api.McpResponse
		}
		Want []struct {
			Query string
			Keys  []string
		}
	}
	if err := json.Unmarshal(b, &data); err != nil {
		t.Fatal(err)
	}
	var groups []page.McpGroup
	for _, g := range data.Groups {
		groups = append(groups, page.McpGroup{Key: g.MergeKey, Items: g.Items})
	}
	if len(data.Want) == 0 {
		t.Fatal("nothing recorded")
	}
	for _, w := range data.Want {
		got := []string{}
		for _, g := range rank(groups, w.Query) {
			got = append(got, g.Key)
		}
		if !slices.Equal(got, w.Keys) {
			t.Errorf("%q: got %v, Fuse %v", w.Query, got, w.Keys)
		}
	}
}
