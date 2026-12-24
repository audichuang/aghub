package parity

import (
	"path/filepath"
	"testing"
)

// Linux only: APFS and Windows cannot hold a file name that is not UTF-8. The
// Rust CLI prints such paths lossily, and panics on them under --json.
func TestRepairNonUTF8Path(t *testing.T) {
	const bad = "pr\xe9j"
	project := func(f ...func(*sandbox)) func(*sandbox) {
		base := []func(*sandbox){
			put(bad+"/.claude/x", ""),
			put(bad+"/skills-lock.json", `{"version":1,"skills":{"demo":{"source":"o/r","sourceType":"github","computedHash":"x"}}}`),
			func(s *sandbox) { s.Dir = filepath.Join(s.Root, bad) },
		}
		return all(append(base, f...)...)
	}
	legacy := skillIn(bad+"/.agents/skills", "demo")
	repairCases(t, []skillWriteCase{
		{name: "table and json", fixture: project(legacy), steps: previewAndCommit("-p")},
		{name: "refusal", fixture: project(legacy, put(bad+"/.aghub/demo/SKILL.md", manifest("demo", "x: y"))), steps: []skillStep{
			run("-p repair --yes"), run("-p repair --yes --json"), run("-p repair nope"), run("-p repair nope --json"),
		}},
		{name: "lock warning", fixture: project(put(bad+"/skills-lock.json", "{nope")), steps: []skillStep{
			run("-p repair"), run("-p repair --json"), run("-p repair --yes --json"),
		}},
		{name: "agent settings warning", fixture: project(legacy, put("data\xe9/agents.json", "{"),
			func(s *sandbox) { s.Vars["AGHUB_DATA_DIR"] = filepath.Join(s.Root, "data\xe9") }),
			steps: previewAndCommit("-p")},
	})
}
