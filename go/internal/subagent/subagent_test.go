package subagent

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

// testdata/oracle.json is what aghub-cli 2.44.3 read from each file and wrote
// back after `update sub-agents <name> --description new`.
func TestOracle(t *testing.T) {
	data, err := os.ReadFile("testdata/oracle.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Agent, Stem, In, Name string
		Description           *string
		Instruction           *string
		Updated               *string
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	text := func(s *string) string {
		if s == nil {
			return "<none>"
		}
		return *s
	}
	for _, c := range cases {
		var a model.SubAgent
		if c.Agent == "codex" {
			dir := t.TempDir()
			if err := os.WriteFile(dir+"/"+c.Stem+".toml", []byte(c.In), 0o600); err != nil {
				t.Fatal(err)
			}
			a = loadCodex(dir)[0]
		} else {
			a = Parse(c.In, c.Stem)
		}
		if a.Name != c.Name || text(a.Description) != text(c.Description) || text(a.Instruction) != text(c.Instruction) {
			t.Errorf("%s %s: read %q %q %q, want %q %q %q", c.Agent, c.Stem,
				a.Name, text(a.Description), text(a.Instruction), c.Name, text(c.Description), text(c.Instruction))
		}
		if c.Updated == nil {
			continue
		}
		description := "new"
		a.Description = &description
		out := render(t, a)
		if c.Agent == "codex" {
			out = RenderCodex(a, c.In)
		}
		if out != *c.Updated {
			t.Errorf("%s %s: wrote %q\nwant  %q", c.Agent, c.Stem, out, *c.Updated)
		}
	}
}
