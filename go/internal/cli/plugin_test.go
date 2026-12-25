package cli

import (
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/testhome"
)

// The last resort on a network where only a browser can download (Go only).
func TestMarketplaceFromADownloadedZip(t *testing.T) {
	isolate(t)
	w := testhome.NewPluginWorld(t, "fail")
	catalog := func(version string) map[string]string {
		return map[string]string{
			".claude-plugin/marketplace.json": `{"name":"acme","plugins":[{"name":"near","source":"./near"}]}`,
			"near/.claude-plugin/plugin.json": `{"name":"near","version":"` + version + `"}`,
		}
	}
	for _, step := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"plugin", "marketplace", "add", "acme/market", "--archive", w.Zip("acme/market", 'a', catalog("1.0.0"))}, 0,
			"Imported from the ZIP file: acme/market@aaaaaaa\nAdded marketplace acme (local:"},
		{[]string{"plugin", "install", "near@acme"}, 0, "Installed near@acme 1.0.0"},
		{[]string{"plugin", "marketplace", "update", "acme", "--archive", w.Zip("acme/market", 'b', catalog("2.0.0"))}, 0,
			"Imported from the ZIP file: acme/market@bbbbbbb\nnear@acme moves to a new major version: 1.0.0 -> 2.0.0\nUpdated marketplace acme\n"},
		{[]string{"plugin", "marketplace", "update", "--archive", "x.zip"}, 1, "--archive needs the NAME"},
		{[]string{"plugin", "marketplace", "update", "acme", "--archive", w.Zip("acme/other", 'c', catalog("1.0.0"))}, 1, "another repository"},
	} {
		code, stdout, stderr := runCLI(step.args...)
		if code != step.code || !strings.Contains(stdout+stderr, step.want) {
			t.Fatalf("%v: exit %d\n%s%s", step.args, code, stdout, stderr)
		}
	}
	if got := w.Installed()["near@acme"]; got != "2.0.0" {
		t.Error(got)
	}
}
