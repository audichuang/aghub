package api

import (
	"encoding/json"
	"os"
	"testing"
)

func decode(t *testing.T, name string, out any) {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name + ".json")
	if err == nil {
		err = json.Unmarshal(b, out)
	}
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// testdata is what aghub-api 2.44.3 answered over scripts/real-api.sh's home
// (descriptions cut, home path rewritten), so a type here cannot drift from the
// wire format the way a hand-written recording can.
func TestRealAnswers(t *testing.T) {
	var (
		agents   []Agent
		avail    []Availability
		disabled Disabled
		skills   []Skill
		lock     Lock
		updates  Updates
		usage    []Usage
		tree     TreeNode
	)
	decode(t, "agents", &agents)
	decode(t, "availability", &avail)
	decode(t, "disabled", &disabled)
	decode(t, "skills", &skills)
	decode(t, "lock-global", &lock)
	decode(t, "check-updates", &updates)
	decode(t, "usage", &usage)
	decode(t, "tree", &tree)

	switch {
	case agents[0].DisplayName == "" || !avail[0].IsAvailable:
		t.Errorf("agents %+v %+v", agents[0], avail[0])
	case skills[0].SourcePath == "" || skills[0].CanonicalPath == "":
		t.Errorf("skill %+v", skills[0])
	case lock.Skills[0].SourceURL == "" || lock.Skills[0].ContentHash == "":
		t.Errorf("lock %+v", lock.Skills[0])
	case len(updates) != 4 || updates[0].Status != "uncheckable" || updates[0].Reason != "network":
		t.Errorf("updates %+v", updates)
	case usage[len(usage)-1].UsageCount != 12 || usage[len(usage)-1].LastUsedAt == 0:
		t.Errorf("usage %+v", usage)
	case len(tree.Children) == 0 || tree.Kind != "directory":
		t.Errorf("tree %+v", tree)
	}
}

// An older aghub-api on a remote host answers the rows bare.
func TestBareArrayOfUpdates(t *testing.T) {
	var u Updates
	if err := json.Unmarshal([]byte(`[{"name":"pdf","status":"updateAvailable"}]`), &u); err != nil || len(u) != 1 {
		t.Errorf("%+v, %v", u, err)
	}
}
