package e2e_test

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/platform"
	"github.com/audichuang/aghub/go/server"
)

// Two skills of one repository follow two branches, and only ZIPs get through:
// each branch is asked for by itself and neither ever writes the other's skill.
func TestAZIPServesOnlyItsOwnBranch(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	w := open(t)
	const url = "https://github.com/aghub-e2e/two"
	// GitHub names the folder after the branch, or the commit for HEAD.zip, and
	// both branches hold both skills.
	pack := func(suffix, commit, body string) string {
		t.Helper()
		if len(commit) == 1 {
			commit = strings.Repeat(commit, 40)
		}
		path := filepath.Join(t.TempDir(), "two.zip")
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		z := zip.NewWriter(f)
		if err := z.SetComment(commit); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"on-main", "on-dev"} {
			e, err := z.Create("two-" + suffix + "/skills/" + name + "/SKILL.md")
			if err != nil {
				t.Fatal(err)
			}
			e.Write([]byte("---\nname: " + name + "\ndescription: d\n---\n" + body + "\n"))
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}
	install := func(file, name string, ref ...string) {
		w.aghub(home, append([]string{"-g", "-a", "claude", "source", "sync", url, "--archive", file, "--skill", name,
			"--install-missing", "--yes"}, ref...)...)
	}
	headName := strings.Repeat("a", 40)
	install(pack(headName, "a", "MAIN-v1"), "on-main") // its lock entry names no ref
	install(pack("dev", "b", "DEV-v1"), "on-dev", "--ref", "dev")
	main2, dev2 := pack(strings.Repeat("c", 40), "c", "MAIN-v2"), pack("dev", "d", "DEV-v2")

	s, base, err := platform.StartServer(server.Options{Keyring: func() (server.Keyring, error) {
		return &memoryKeyring{items: map[string]string{}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var asked []string
	client := func(answer map[string]string) *api.Client {
		asked = nil
		c := api.New(base)
		c.AskZIP = func(_ context.Context, b api.Blocked) string {
			asked = append(asked, b.Ref+" "+strings.TrimPrefix(b.Download, url+"/archive/"))
			return answer[b.Ref]
		}
		return c
	}
	ctx, yes := context.Background(), true
	holds := func(name, body string) {
		t.Helper()
		if got := w.read(at(".aghub", name, "SKILL.md")); !strings.Contains(got, body) {
			t.Errorf("%s holds %q, want %s", name, got, body)
		}
	}
	batch := api.ApplySkillUpdatesRequest{Source: url, Names: []string{"on-main", "on-dev"}, Scope: "global", Confirm: &yes}

	// The dev ZIP given for both: the default branch refuses it.
	c := client(map[string]string{"": dev2, "dev": dev2})
	// pick is the user going through the sources the check could not reach.
	pick := func(c *api.Client, files map[string]string) (names []string) {
		t.Helper()
		if _, err := c.CheckSkillUpdates(ctx, "global", "", false, ""); err != nil {
			t.Fatal(err)
		}
		for _, b := range c.Unreached("global", "") {
			names = append(names, b.Ref+" "+strings.TrimPrefix(b.Download, url+"/archive/"))
			if file := files[b.Ref]; file != "" {
				if _, err := c.UseZIP(ctx, b, file); err != nil {
					t.Fatal(err)
				}
			}
		}
		slices.Sort(names)
		return names
	}
	if got := strings.Join(pick(c, map[string]string{"": dev2, "dev": dev2}), ", "); got != " HEAD.zip, dev dev.zip" || len(asked) != 0 {
		t.Errorf("unreached %q, asked %q", got, asked)
	}
	one, err := c.ApplySkillUpdate(ctx, api.ApplySkillUpdateRequest{Name: "on-main", Scope: "global", Confirm: &yes}, "")
	if err != nil || one.Success || one.Error == nil || !strings.Contains(*one.Error, "/archive/HEAD.zip") {
		t.Errorf("the dev ZIP updated a skill of the default branch: %+v %v", one, err)
	}
	holds("on-main", "MAIN-v1")

	// Only dev's ZIP: the other skill is left alone.
	c = client(map[string]string{"dev": dev2})
	out, err := c.ApplySkillUpdates(ctx, batch, "")
	if err != nil || len(out.Results) != 2 || out.Results[0].Success || !out.Results[1].Success {
		t.Errorf("batch with one ZIP: %+v %v", out, err)
	}
	holds("on-main", "MAIN-v1")
	holds("on-dev", "DEV-v2")

	// Each its own ZIP: asked once each, then every step goes on with them.
	dev3 := pack("dev", "e", "DEV-v3")
	c = client(nil)
	pick(c, map[string]string{"": main2, "dev": dev3})
	rows, err := c.CheckSkillUpdates(ctx, "global", "", false, "")
	for _, row := range rows {
		if strings.HasPrefix(row.Name, "on-") && row.Status != "updateAvailable" {
			t.Errorf("check: %+v", row)
		}
	}
	if err != nil || len(rows) < 2 {
		t.Errorf("check: %+v %v", rows, err)
	}
	// The source's page compares one ref and leaves the other unjudged.
	diff, err := c.DiffSkillSource(ctx, "global", "", url, "", "")
	if err != nil || len(diff.Skills) != 2 {
		t.Errorf("diff: %+v %v", diff, err)
	}
	if out, err = c.ApplySkillUpdates(ctx, batch, ""); err != nil || !out.Results[0].Success || !out.Results[1].Success {
		t.Errorf("batch: %+v %v", out, err)
	}
	holds("on-main", "MAIN-v2")
	holds("on-dev", "DEV-v3")
	if len(asked) != 0 || len(c.Unreached("global", "")) != 0 {
		t.Errorf("asked for %q, unreached %v", asked, c.Unreached("global", ""))
	}
}
